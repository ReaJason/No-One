package files

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

type archivePluginCallSpec struct {
	action          string
	targetPath      string
	params          map[string]any
	authScope       *store.ActivityAuthScope
	args            map[string]any
	highRisk        bool
	summaryPrefix   string
	mapOutputExists bool
	blockedSummary  string
}

func (s *Service) invokeArchivePlugin(ctx context.Context, actor hostdeps.Actor, siteID string, spec archivePluginCallSpec) (*store.Site, *session.PluginExecResponse, error) {
	timeout := max(s.host.FileTimeout(), 66*time.Second)
	call, err := s.host.NewRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, spec.action, siteID, spec.targetPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    spec.summaryPrefix + " denied or failed",
			Params:     spec.params,
			TargetPath: spec.targetPath,
			AuthScope:  spec.authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   spec.highRisk,
		})
		return nil, nil, err
	}
	defer call.Cancel()
	reqCtx, site, keys, pc := call.Ctx, call.Site, call.Keys, call.Sess

	payload, entry, pluginVer, _, err := s.host.ResolveBuiltinPluginArtifact(reqCtx, site, keys, pc, assets.PluginIDArchivePack)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			fErr := &fsmanager.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("archive.pack plugin is not available for runtime %q", site.Runtime)}
			s.host.LogActivityWithDetails(ctx, actor, spec.action, site.ID, spec.targetPath, "deny", fErr.Code, &store.ActivityDetails{
				Summary:    spec.summaryPrefix + " unsupported on site runtime",
				Params:     spec.params,
				TargetPath: spec.targetPath,
				AuthScope:  spec.authScope,
				Result:     s.host.ErrorResultDetails(fErr),
				HighRisk:   spec.highRisk,
			})
			return nil, nil, fErr
		}
		s.host.LogActivityWithDetails(ctx, actor, spec.action, site.ID, spec.targetPath, "allow", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    spec.summaryPrefix + " failed to resolve plugin artifact",
			Params:     spec.params,
			TargetPath: spec.targetPath,
			AuthScope:  spec.authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   spec.highRisk,
		})
		return nil, nil, err
	}

	resp, err := pc.InvokePlugin(reqCtx, session.PluginExecRequest{
		PluginID:    assets.PluginIDArchivePack,
		PluginVer:   pluginVer,
		Payload:     payload,
		ForceInline: false,
		Entry:       entry,
		Args:        spec.args,
		TimeoutMS:   s.host.BuiltinPluginExecDefaultTimeoutMS(assets.PluginIDArchivePack),
	})
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, spec.action, site.ID, spec.targetPath, "allow", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    spec.summaryPrefix + " failed",
			Params:     spec.params,
			TargetPath: spec.targetPath,
			AuthScope:  spec.authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   spec.highRisk,
		})
		return nil, nil, err
	}
	if !resp.OK {
		pErr := &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
		s.host.LogActivityWithDetails(ctx, actor, spec.action, site.ID, spec.targetPath, "allow", s.host.ErrorCodeOf(pErr), &store.ActivityDetails{
			Summary:    spec.summaryPrefix + " failed",
			Params:     spec.params,
			TargetPath: spec.targetPath,
			AuthScope:  spec.authScope,
			Result:     s.host.ErrorResultDetails(pErr),
			HighRisk:   spec.highRisk,
		})
		return nil, nil, pErr
	}
	if ntlv.ScalarString(resp.Data["ok"]) != "1" {
		code := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_code"]))
		if spec.mapOutputExists && code == "output_exists" {
			code = "already_exists"
		}
		if code == "" {
			code = "io_error"
		}
		msg := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_message"]))
		if msg == "" {
			msg = code
		}
		fErr := &fsmanager.Error{Code: code, Message: msg}
		summary := spec.summaryPrefix + " failed"
		if spec.blockedSummary != "" {
			summary = spec.blockedSummary
		}
		s.host.LogActivityWithDetails(ctx, actor, spec.action, site.ID, spec.targetPath, DecisionForFileErr(fErr), fErr.Code, &store.ActivityDetails{
			Summary:    summary,
			Params:     spec.params,
			TargetPath: spec.targetPath,
			AuthScope:  spec.authScope,
			Result:     s.host.ErrorResultDetails(fErr),
			HighRisk:   spec.highRisk,
		})
		return nil, nil, fErr
	}
	return site, resp, nil
}

func (s *Service) validateArchivePackInput(
	ctx context.Context,
	actor hostdeps.Actor,
	siteID, output, format string,
	cleanPaths []string,
	level int,
	password string,
	allowedRoots []string,
	params map[string]any,
	authScope *store.ActivityAuthScope,
) ([]string, error) {
	reject := func(target, summary string, err error) ([]string, error) {
		s.host.LogActivityWithDetails(ctx, actor, "file.archive", siteID, target, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    summary,
			Params:     params,
			TargetPath: target,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if len(cleanPaths) == 0 {
		return reject(output, "Archive creation rejected due to missing input paths", fmt.Errorf("%w: paths is required", hostdeps.ErrInvalidInput))
	}
	if output == "" {
		return reject("", "Archive creation rejected due to missing output path", fmt.Errorf("%w: output is required", hostdeps.ErrInvalidInput))
	}
	if format != "zip" {
		return reject(output, "Archive creation rejected due to unsupported format", fmt.Errorf("%w: unsupported archive format %q (supported: zip)", hostdeps.ErrInvalidInput, format))
	}
	if level < 0 || level > 9 {
		return reject(output, "Archive creation rejected due to invalid compression level", fmt.Errorf("%w: compression level must be between 0 and 9", hostdeps.ErrInvalidInput))
	}
	if len(password) > 1024 {
		return reject(output, "Archive creation rejected due to invalid password", fmt.Errorf("%w: password must not exceed 1024 UTF-8 bytes", hostdeps.ErrInvalidInput))
	}
	if len(allowedRoots) > 0 {
		for _, p := range cleanPaths {
			if err := fsmanager.CheckAllowedRoots(p, allowedRoots); err != nil {
				return reject(p, "Archive creation rejected by allowed_roots boundary", err)
			}
		}
		if err := fsmanager.CheckAllowedRoots(output, allowedRoots); err != nil {
			return reject(output, "Archive creation rejected by allowed_roots boundary", err)
		}
	}
	archiveWarnings, planErr := s.host.ArchivePlanWarnings(cleanPaths, output)
	if planErr != nil {
		return reject(output, "Archive creation rejected by local cycle preflight", planErr)
	}
	return archiveWarnings, nil
}

func (s *Service) FilePackArchive(ctx context.Context, actor hostdeps.Actor, siteID string, req FileArchiveRequest) (*FileArchiveResponse, error) {
	cleanPaths := make([]string, 0, len(req.Paths))
	for _, p := range req.Paths {
		if cleaned := hostdeps.SanitizePath(p); cleaned != "" {
			cleanPaths = append(cleanPaths, cleaned)
		}
	}
	output := hostdeps.SanitizePath(req.Output)
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "zip"
	}
	level := 6
	if req.Level != nil {
		level = *req.Level
	}
	includeRoot := true
	if req.IncludeRoot != nil {
		includeRoot = *req.IncludeRoot
	}
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"paths":        cleanPaths,
		"path_count":   len(cleanPaths),
		"output":       output,
		"format":       format,
		"level":        level,
		"overwrite":    req.Overwrite,
		"include_root": includeRoot,
	}
	if req.Password != "" {
		params["password"] = req.Password
		params["encrypted"] = true
	} else {
		params["encrypted"] = false
	}

	archiveWarnings, err := s.validateArchivePackInput(ctx, actor, siteID, output, format, cleanPaths, level, req.Password, req.AllowedRoots, params, authScope)
	if err != nil {
		return nil, err
	}

	overwriteFlag := "0"
	if req.Overwrite {
		overwriteFlag = "1"
	}
	includeRootFlag := "0"
	if includeRoot {
		includeRootFlag = "1"
	}
	args := map[string]any{
		"action":       []byte("compress"),
		"paths":        []byte(strings.Join(cleanPaths, "\n")),
		"output":       []byte(output),
		"format":       []byte(format),
		"level":        []byte(strconv.Itoa(level)),
		"overwrite":    []byte(overwriteFlag),
		"include_root": []byte(includeRootFlag),
	}
	if len(req.AllowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(req.AllowedRoots, "\n"))
	}
	if req.Password != "" {
		args["password"] = []byte(req.Password)
	}

	site, resp, err := s.invokeArchivePlugin(ctx, actor, siteID, archivePluginCallSpec{
		action:          "file.archive",
		targetPath:      output,
		params:          params,
		authScope:       authScope,
		args:            args,
		highRisk:        true,
		summaryPrefix:   "Archive creation",
		mapOutputExists: true,
	})
	if err != nil {
		return nil, err
	}

	archivePath := hostdeps.SanitizePath(ntlv.ScalarString(resp.Data["archive"]))
	if archivePath == "" {
		archivePath = output
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(archivePath, req.AllowedRoots); err != nil {
			s.host.LogActivityWithDetails(ctx, actor, "file.archive", site.ID, archivePath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive output path rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: archivePath,
				AuthScope:  authScope,
				Result:     s.host.ErrorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
	}
	archiveFormat := strings.TrimSpace(ntlv.ScalarString(resp.Data["format"]))
	if archiveFormat == "" {
		archiveFormat = format
	}
	filesCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["files"])))
	dirsCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["directories"])))
	skippedCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["skipped"])))
	sizeBytes, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["size"])), 10, 64)
	durationMS, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["duration_ms"])), 10, 64)
	if durationMS <= 0 {
		durationMS = resp.DurationMS
	}
	out := &FileArchiveResponse{
		Archive:     archivePath,
		Format:      archiveFormat,
		Files:       filesCount,
		Directories: dirsCount,
		Skipped:     skippedCount,
		Size:        sizeBytes,
		SHA256:      strings.TrimSpace(ntlv.ScalarString(resp.Data["sha256"])),
		DurationMS:  durationMS,
		Encrypted:   strings.TrimSpace(ntlv.ScalarString(resp.Data["encrypted"])) == "1",
		Warnings:    archiveWarnings,
	}
	s.host.LogActivityWithDetails(ctx, actor, "file.archive", site.ID, archivePath, "allow", "ok", &store.ActivityDetails{
		Summary:    "Created remote archive",
		Params:     params,
		TargetPath: archivePath,
		AuthScope:  authScope,
		Result: map[string]any{
			"archive":     out.Archive,
			"format":      out.Format,
			"files":       out.Files,
			"directories": out.Directories,
			"skipped":     out.Skipped,
			"size":        out.Size,
			"sha256":      out.SHA256,
			"duration_ms": out.DurationMS,
		},
		HighRisk: true,
	})
	return out, nil
}
