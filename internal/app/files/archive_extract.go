package files

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/ntlv"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

func (s *Service) validateArchiveExtractInput(
	ctx context.Context,
	actor hostdeps.Actor,
	siteID, archive, output, format string,
	req FileExtractArchiveRequest,
	params map[string]any,
	authScope *store.ActivityAuthScope,
) error {
	reject := func(target, summary string, err error) error {
		s.host.LogActivityWithDetails(ctx, actor, "file.archive.extract", siteID, target, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    summary,
			Params:     params,
			TargetPath: target,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return err
	}
	if archive == "" || output == "" {
		return reject(output, "Archive extraction rejected due to missing archive or output path", fmt.Errorf("%w: archive and output are required", hostdeps.ErrInvalidInput))
	}
	if format != "zip" {
		return reject(output, "Archive extraction rejected due to unsupported format", fmt.Errorf("%w: unsupported archive format %q (supported: zip)", hostdeps.ErrInvalidInput, format))
	}
	if len(req.Password) > 1024 {
		return reject(output, "Archive extraction rejected due to invalid password", fmt.Errorf("%w: password must not exceed 1024 UTF-8 bytes", hostdeps.ErrInvalidInput))
	}
	if req.MaxFiles != nil && *req.MaxFiles < 0 {
		return reject(output, "Archive extraction rejected due to invalid max_files", fmt.Errorf("%w: max_files must be >= 0", hostdeps.ErrInvalidInput))
	}
	if req.MaxTotalBytes != nil && *req.MaxTotalBytes < 0 {
		return reject(output, "Archive extraction rejected due to invalid max_total_bytes", fmt.Errorf("%w: max_total_bytes must be >= 0", hostdeps.ErrInvalidInput))
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(archive, req.AllowedRoots); err != nil {
			return reject(archive, "Archive extraction rejected by allowed_roots boundary", err)
		}
		if err := fsmanager.CheckAllowedRoots(output, req.AllowedRoots); err != nil {
			return reject(output, "Archive extraction rejected by allowed_roots boundary", err)
		}
	}
	return nil
}

func (s *Service) FileExtractArchive(ctx context.Context, actor hostdeps.Actor, siteID string, req FileExtractArchiveRequest) (*FileExtractArchiveResponse, error) {
	archive := hostdeps.SanitizePath(req.Archive)
	output := hostdeps.SanitizePath(req.Output)
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "zip"
	}
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"archive":   archive,
		"output":    output,
		"format":    format,
		"overwrite": req.Overwrite,
	}
	if req.Password != "" {
		params["password"] = req.Password
	}
	if req.MaxFiles != nil {
		params["max_files"] = *req.MaxFiles
	}
	if req.MaxTotalBytes != nil {
		params["max_total_bytes"] = *req.MaxTotalBytes
	}
	if err := s.validateArchiveExtractInput(ctx, actor, siteID, archive, output, format, req, params, authScope); err != nil {
		return nil, err
	}

	overwriteFlag := "0"
	if req.Overwrite {
		overwriteFlag = "1"
	}
	args := map[string]any{
		"action":    []byte("extract"),
		"archive":   []byte(archive),
		"output":    []byte(output),
		"format":    []byte(format),
		"overwrite": []byte(overwriteFlag),
	}
	if req.MaxFiles != nil {
		args["max_files"] = []byte(strconv.Itoa(*req.MaxFiles))
	}
	if req.MaxTotalBytes != nil {
		args["max_total_bytes"] = []byte(strconv.FormatInt(*req.MaxTotalBytes, 10))
	}
	if req.Password != "" {
		args["password"] = []byte(req.Password)
	}
	if len(req.AllowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(req.AllowedRoots, "\n"))
	}

	site, resp, err := s.invokeArchivePlugin(ctx, actor, siteID, archivePluginCallSpec{
		action:         "file.archive.extract",
		targetPath:     output,
		params:         params,
		authScope:      authScope,
		args:           args,
		highRisk:       true,
		summaryPrefix:  "Archive extraction",
		blockedSummary: "Archive extraction blocked or failed",
	})
	if err != nil {
		return nil, err
	}

	archivePath := hostdeps.SanitizePath(ntlv.ScalarString(resp.Data["archive"]))
	if archivePath == "" {
		archivePath = archive
	}
	outputPath := hostdeps.SanitizePath(ntlv.ScalarString(resp.Data["output"]))
	if outputPath == "" {
		outputPath = output
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(outputPath, req.AllowedRoots); err != nil {
			s.host.LogActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, outputPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive extraction output rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: outputPath,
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
	symlinksCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["symlinks"])))
	bytesExtracted, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["bytes_extracted"])), 10, 64)
	durationMS, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["duration_ms"])), 10, 64)
	if durationMS <= 0 {
		durationMS = resp.DurationMS
	}
	out := &FileExtractArchiveResponse{
		Archive:        archivePath,
		Output:         outputPath,
		Format:         archiveFormat,
		Files:          filesCount,
		Directories:    dirsCount,
		Symlinks:       symlinksCount,
		BytesExtracted: bytesExtracted,
		DurationMS:     durationMS,
	}
	s.host.LogActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, outputPath, "allow", "ok", &store.ActivityDetails{
		Summary:    "Extracted remote archive",
		Params:     params,
		TargetPath: outputPath,
		AuthScope:  authScope,
		Result: map[string]any{
			"archive":         out.Archive,
			"output":          out.Output,
			"format":          out.Format,
			"files":           out.Files,
			"directories":     out.Directories,
			"symlinks":        out.Symlinks,
			"bytes_extracted": out.BytesExtracted,
			"duration_ms":     out.DurationMS,
		},
		HighRisk: true,
	})
	return out, nil
}
