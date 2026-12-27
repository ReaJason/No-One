package files

import (
	"context"
	"fmt"

	"noone/internal/app/hostdeps"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

func (s *Service) FileWrite(ctx context.Context, actor hostdeps.Actor, siteID string, req fsmanager.WriteRequest) (*fsmanager.WriteResponse, error) {
	reqPath := hostdeps.SanitizePath(req.Path)
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"content_bytes":  len(req.Content),
		"content_sha256": s.host.SHA256Prefix(req.Content, 16),
		"create_parents": req.CreateParents,
		"overwrite":      req.Overwrite,
	}
	site, cli, cancel, err := s.NewFSClient(ctx, siteID)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.write", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "Denied or failed file write",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.WriteContext(ctx, req)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.write", site.ID, reqPath, DecisionForFileErr(err), s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File write failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := hostdeps.SanitizePath(resp.ResolvedPath)
	s.host.RecordFSFileWriteCache(site.ID, req, resp)
	s.host.LogActivityWithDetails(ctx, actor, "file.write", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Wrote remote file",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"bytes_written": resp.BytesWritten,
			"mtime":         resp.Mtime,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileDelete(ctx context.Context, actor hostdeps.Actor, siteID string, req fsmanager.DeleteRequest) (*fsmanager.DeleteResponse, error) {
	reqPath := hostdeps.SanitizePath(req.Path)
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"recursive":      req.Recursive,
	}
	site, cli, cancel, err := s.NewFSClient(ctx, siteID)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.delete", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File delete denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.DeleteContext(ctx, req)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.delete", site.ID, reqPath, DecisionForFileErr(err), s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File delete failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := hostdeps.SanitizePath(resp.ResolvedPath)
	s.host.LogActivityWithDetails(ctx, actor, "file.delete", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Deleted remote path",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"deleted_count": resp.DeletedCount,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileMkdir(ctx context.Context, actor hostdeps.Actor, siteID string, req fsmanager.MkdirRequest) (*fsmanager.MkdirResponse, error) {
	reqPath := hostdeps.SanitizePath(req.Path)
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"create_parents": req.CreateParents,
	}
	site, cli, cancel, err := s.NewFSClient(ctx, siteID)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.mkdir", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "Directory creation denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.MkdirContext(ctx, req)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.mkdir", site.ID, reqPath, DecisionForFileErr(err), s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "Directory creation failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := hostdeps.SanitizePath(resp.ResolvedPath)
	s.host.LogActivityWithDetails(ctx, actor, "file.mkdir", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Created remote directory",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileRename(ctx context.Context, actor hostdeps.Actor, siteID string, req fsmanager.RenameRequest) (*fsmanager.RenameResponse, error) {
	reqPath := hostdeps.SanitizePath(req.Path)
	newPath := hostdeps.SanitizePath(req.NewPath)
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"new_path":       newPath,
		"overwrite":      req.Overwrite,
	}
	site, cli, cancel, err := s.NewFSClient(ctx, siteID)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.rename", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File rename denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.RenameContext(ctx, req)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.rename", site.ID, reqPath, DecisionForFileErr(err), s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File rename failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := hostdeps.SanitizePath(resp.ResolvedPath)
	s.host.LogActivityWithDetails(ctx, actor, "file.rename", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Renamed remote path",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"new_path":      newPath,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileCopy(ctx context.Context, actor hostdeps.Actor, siteID string, req fsmanager.CopyRequest) (*fsmanager.CopyResponse, error) {
	reqPath := hostdeps.SanitizePath(req.Path)
	newPath := hostdeps.SanitizePath(req.NewPath)
	recursive := true
	if req.Recursive != nil {
		recursive = *req.Recursive
	}
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"new_path":       newPath,
		"overwrite":      req.Overwrite,
		"recursive":      recursive,
		"create_parents": req.CreateParents,
	}
	if reqPath == "" || newPath == "" {
		err := fmt.Errorf("%w: path and new_path are required", hostdeps.ErrInvalidInput)
		s.host.LogActivityWithDetails(ctx, actor, "file.copy", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File copy rejected due to missing source or destination path",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	site, cli, cancel, err := s.NewFSClient(ctx, siteID)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.copy", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File copy denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	req.Path = reqPath
	req.NewPath = newPath
	resp, err := cli.CopyContext(ctx, req)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.copy", site.ID, reqPath, DecisionForFileErr(err), s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File copy failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := hostdeps.SanitizePath(resp.ResolvedPath)
	s.host.LogActivityWithDetails(ctx, actor, "file.copy", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Copied remote path",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"new_path":      newPath,
			"copied_files":  resp.CopiedFiles,
			"copied_dirs":   resp.CopiedDirs,
			"bytes_copied":  resp.BytesCopied,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileSetAttributes(ctx context.Context, actor hostdeps.Actor, siteID string, req fsmanager.SetAttributesRequest) (*fsmanager.SetAttributesResponse, error) {
	reqPath := hostdeps.SanitizePath(req.Path)
	req.Path = reqPath
	if err := fsmanager.ValidateSetAttributesRequest(req); err != nil {
		return nil, err
	}
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{"requested_path": reqPath}
	if req.Mode != nil {
		params["mode"] = *req.Mode
	}
	if req.Mtime != nil {
		params["mtime"] = *req.Mtime
	}
	if req.Atime != nil {
		params["atime"] = *req.Atime
	}
	site, cli, cancel, err := s.NewFSClient(ctx, siteID)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.setattr", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File attribute edit denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.SetAttributesContext(ctx, req)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.setattr", site.ID, reqPath, DecisionForFileErr(err), s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File attribute edit failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := hostdeps.SanitizePath(resp.ResolvedPath)
	s.host.LogActivityWithDetails(ctx, actor, "file.setattr", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Edited remote file attributes",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"mode":          resp.Mode,
			"mtime":         resp.Mtime,
			"atime":         resp.Atime,
		},
		HighRisk: true,
	})
	return resp, nil
}
