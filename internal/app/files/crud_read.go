package files

import (
	"context"
	"errors"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

func (s *Service) NewFSClient(ctx context.Context, siteID string) (*store.Site, *fsmanager.Client, context.CancelFunc, error) {
	resolved, err := s.host.ResolveActiveSiteAndKeys(ctx, siteID)
	if err != nil {
		return nil, nil, nil, err
	}
	// Bind per-request timeout on transport/chunk rather than clamping an entire multi-chunk transfer to one timeout.
	sess, err := s.host.AcquireSiteSession(resolved, s.host.FileTimeout())
	if err != nil {
		return nil, nil, nil, err
	}
	site := resolved.Site
	if _, err := assets.ResolveBaselinePluginArtifact(fsmanager.PluginID, site.Runtime); err != nil {
		return nil, nil, nil, err
	}
	keys := resolved.Keys
	resolver := func(callCtx context.Context) ([]byte, string, error) {
		payload, entry, _, _, rerr := s.host.ResolveBuiltinPluginArtifact(callCtx, site, keys, sess, fsmanager.PluginID)
		return payload, entry, rerr
	}
	cleanup := func() {}
	return site, fsmanager.NewLazyClientWithTimeout(sess, resolver, s.host.FileTimeout()), cleanup, nil
}

func (s *Service) FileList(ctx context.Context, actor hostdeps.Actor, siteID string, req fsmanager.ListRequest) (*fsmanager.ListResponse, error) {
	reqPath := hostdeps.SanitizePath(req.Path)
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileRead, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"page":           req.Page,
		"page_size":      req.PageSize,
	}
	if req.Sort != "" {
		params["sort"] = req.Sort
	}
	if req.Order != "" {
		params["order"] = req.Order
	}
	site, cli, cancel, err := s.NewFSClient(ctx, siteID)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.list", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to list directory",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.ListContext(ctx, req)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.list", site.ID, reqPath, DecisionForFileErr(err), s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to list directory",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
		})
		return nil, err
	}
	resolved := hostdeps.SanitizePath(resp.ResolvedPath)
	s.host.RecordFSDirCache(site.ID, resp)
	s.host.LogActivityWithDetails(ctx, actor, "file.list", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Listed directory entries",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"entry_count":   len(resp.Entries),
			"total":         resp.Total,
			"has_more":      resp.HasMore,
		},
	})
	return resp, nil
}

func (s *Service) FileRead(ctx context.Context, actor hostdeps.Actor, siteID string, req fsmanager.ReadRequest) (*fsmanager.ReadResponse, error) {
	reqPath := hostdeps.SanitizePath(req.Path)
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileRead, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"mode":           req.Mode,
		"offset":         req.Offset,
		"start_line":     req.StartLine,
		"limit":          req.Limit,
	}
	site, cli, cancel, err := s.NewFSClient(ctx, siteID)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.read", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to read file",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.ReadContext(ctx, req)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.read", site.ID, reqPath, DecisionForFileErr(err), s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to read file",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
		})
		return nil, err
	}
	resolved := hostdeps.SanitizePath(resp.ResolvedPath)
	s.host.RecordFSFileCache(site.ID, req, resp)
	s.host.LogActivityWithDetails(ctx, actor, "file.read", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Read remote file",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"file_size":     resp.FileSize,
			"bytes_read":    resp.BytesRead,
			"is_binary":     resp.IsBinary,
			"eof":           resp.EOF,
		},
	})
	return resp, nil
}

func (s *Service) FilePathExists(ctx context.Context, siteID, remotePath string) (bool, error) {
	return s.FilePathExistsWithRoots(ctx, siteID, remotePath, nil)
}

func (s *Service) FilePathExistsWithRoots(ctx context.Context, siteID, remotePath string, allowedRoots []string) (bool, error) {
	_, cli, cancel, err := s.NewFSClient(ctx, siteID)
	if err != nil {
		return false, err
	}
	defer cancel()
	_, err = cli.ReadContext(ctx, fsmanager.ReadRequest{
		Path:         remotePath,
		Mode:         "bytes",
		Offset:       0,
		Limit:        1,
		AllowedRoots: allowedRoots,
	})
	if err == nil {
		return true, nil
	}
	if fsErr, ok := errors.AsType[*fsmanager.Error](err); ok {
		switch fsErr.Code {
		case "path_not_found":
			return false, nil
		case "not_a_file":
			return true, nil
		case "permission_denied":
			// Target exists on disk when the plugin specifically reports unreadable file rather than root denial.
			msg := strings.ToLower(fsErr.Message)
			if strings.Contains(msg, "not readable") || strings.Contains(msg, "cannot open file") {
				return true, nil
			}
		}
	}
	return false, err
}
