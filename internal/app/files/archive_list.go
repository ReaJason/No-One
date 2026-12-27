package files

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/ntlv"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

func (s *Service) validateArchiveListInput(
	ctx context.Context,
	actor hostdeps.Actor,
	siteID, archive, format, password string,
	allowedRoots []string,
	params map[string]any,
	authScope *store.ActivityAuthScope,
) error {
	reject := func(target, summary string, err error) error {
		s.host.LogActivityWithDetails(ctx, actor, "file.archive.list", siteID, target, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    summary,
			Params:     params,
			TargetPath: target,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
		})
		return err
	}
	if archive == "" {
		return reject("", "Archive listing rejected due to missing archive path", fmt.Errorf("%w: archive is required", hostdeps.ErrInvalidInput))
	}
	if format != "zip" {
		return reject(archive, "Archive listing rejected due to unsupported format", fmt.Errorf("%w: unsupported archive format %q (supported: zip)", hostdeps.ErrInvalidInput, format))
	}
	if len(password) > 1024 {
		return reject(archive, "Archive listing rejected due to invalid password", fmt.Errorf("%w: password must not exceed 1024 UTF-8 bytes", hostdeps.ErrInvalidInput))
	}
	if len(allowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(archive, allowedRoots); err != nil {
			return reject(archive, "Archive listing rejected by allowed_roots boundary", err)
		}
	}
	return nil
}

func (s *Service) FileListArchive(ctx context.Context, actor hostdeps.Actor, siteID string, req FileListArchiveRequest) (*FileListArchiveResponse, error) {
	archive := hostdeps.SanitizePath(req.Archive)
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "zip"
	}
	page := max(req.Page, 1)
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 200
	}
	if pageSize > 1000 {
		pageSize = 1000
	}
	filter := strings.TrimSpace(req.Filter)
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileRead, req.AllowedRoots)
	params := map[string]any{
		"archive":   archive,
		"format":    format,
		"page":      page,
		"page_size": pageSize,
	}
	if filter != "" {
		params["filter"] = filter
	}
	if req.Password != "" {
		params["password"] = req.Password
	}
	if err := s.validateArchiveListInput(ctx, actor, siteID, archive, format, req.Password, req.AllowedRoots, params, authScope); err != nil {
		return nil, err
	}

	args := map[string]any{
		"action":    []byte("list"),
		"archive":   []byte(archive),
		"format":    []byte(format),
		"page":      []byte(strconv.Itoa(page)),
		"page_size": []byte(strconv.Itoa(pageSize)),
	}
	if filter != "" {
		args["filter"] = []byte(filter)
	}
	if req.Password != "" {
		args["password"] = []byte(req.Password)
	}
	if len(req.AllowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(req.AllowedRoots, "\n"))
	}

	site, resp, err := s.invokeArchivePlugin(ctx, actor, siteID, archivePluginCallSpec{
		action:        "file.archive.list",
		targetPath:    archive,
		params:        params,
		authScope:     authScope,
		args:          args,
		highRisk:      false,
		summaryPrefix: "Archive listing",
	})
	if err != nil {
		return nil, err
	}

	archivePath := hostdeps.SanitizePath(ntlv.ScalarString(resp.Data["archive"]))
	if archivePath == "" {
		archivePath = archive
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(archivePath, req.AllowedRoots); err != nil {
			s.host.LogActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archivePath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive path rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: archivePath,
				AuthScope:  authScope,
				Result:     s.host.ErrorResultDetails(err),
			})
			return nil, err
		}
	}

	out, err := parseArchiveListResponse(resp.Data, archivePath, format, page, pageSize)
	if err != nil {
		return nil, err
	}
	s.host.LogActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archivePath, "allow", "ok", &store.ActivityDetails{
		Summary:    "Listed remote archive entries",
		Params:     params,
		TargetPath: archivePath,
		AuthScope:  authScope,
		Result: map[string]any{
			"archive":         out.Archive,
			"total_entries":   out.TotalEntries,
			"safe":            out.Safe,
			"violation_count": out.ViolationCount,
		},
	})
	return out, nil
}

func parseArchiveListResponse(data map[string]any, archivePath, fallbackFormat string, fallbackPage, fallbackPageSize int) (*FileListArchiveResponse, error) {
	entries := []ArchiveEntry{}
	if rawJSON := strings.TrimSpace(ntlv.ScalarString(data["entries_json"])); rawJSON != "" {
		if err := json.Unmarshal([]byte(rawJSON), &entries); err != nil {
			return nil, fmt.Errorf("decode archive entries: %w", err)
		}
	}
	sizeBytes, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(data["size"])), 10, 64)
	totalEntries, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["total_entries"])))
	filteredEntries, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["filtered_entries"])))
	filesCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["files"])))
	dirsCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["directories"])))
	symlinksCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["symlinks"])))
	totalUncomp, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(data["total_uncompressed_bytes"])), 10, 64)
	violationCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["violation_count"])))
	respPage, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["page"])))
	if respPage <= 0 {
		respPage = fallbackPage
	}
	respPageSize, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["page_size"])))
	if respPageSize <= 0 {
		respPageSize = fallbackPageSize
	}
	archiveFormat := strings.TrimSpace(ntlv.ScalarString(data["format"]))
	if archiveFormat == "" {
		archiveFormat = fallbackFormat
	}
	return &FileListArchiveResponse{
		Archive:                archivePath,
		Format:                 archiveFormat,
		Size:                   sizeBytes,
		TotalEntries:           totalEntries,
		FilteredEntries:        filteredEntries,
		Files:                  filesCount,
		Directories:            dirsCount,
		Symlinks:               symlinksCount,
		TotalUncompressedBytes: totalUncomp,
		Safe:                   strings.TrimSpace(ntlv.ScalarString(data["safe"])) == "1" && violationCount == 0,
		ViolationCount:         violationCount,
		FirstViolation:         strings.TrimSpace(ntlv.ScalarString(data["first_violation"])),
		Page:                   respPage,
		PageSize:               respPageSize,
		HasMore:                strings.TrimSpace(ntlv.ScalarString(data["has_more"])) == "1",
		Entries:                entries,
	}, nil
}
