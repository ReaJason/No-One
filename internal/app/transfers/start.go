package transfers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

func (m *Manager) validateSiteForTransfer(ctx context.Context, siteID string, direction TransferDirection, chunkSize int) (*store.Site, string, error) {
	site, err := m.host.Store().GetSite(ctx, siteID)
	if err != nil {
		return nil, "denied or failed", err
	}
	if site.ArchivedAt != nil {
		return nil, "denied for archived site", hostdeps.ErrSiteArchived
	}
	if site.Runtime == "asp" {
		return nil, "unsupported", &fsmanager.Error{Code: "unsupported_runtime", Message: "fs.manager is not supported on Classic ASP"}
	}
	if !site.CredentialBound {
		return nil, "denied before credential binding", hostdeps.ErrCredentialUnbound
	}
	if strings.TrimSpace(site.Endpoint) == "" {
		return nil, "rejected", fmt.Errorf("%w: site endpoint is not configured", hostdeps.ErrInvalidInput)
	}
	if err := ValidateTransferCarrierForSite(site, direction, chunkSize); err != nil {
		return nil, "exceeds traffic carrier limit", err
	}
	return site, "", nil
}

func (m *Manager) enqueueTransferEntry(siteID string, entry *transferEntry) (FileTransferTask, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return FileTransferTask{}, errors.New("service is shutting down")
	}
	m.tasks[entry.task.ID] = entry
	m.order = append(m.order, entry.task.ID)
	m.dispatchSiteLocked(siteID)
	snap, artifactPath := m.snapshotEntryNoStatLocked(entry)
	m.mu.Unlock()
	hydrateArtifactAvailability(&snap, artifactPath)
	m.host.PersistFileTransferSnapshot(snap)
	return snap, nil
}

func (m *Manager) StartFileUploadTransfer(ctx context.Context, actor hostdeps.Actor, siteID string, in StartUploadTransferInput) (*FileTransferTask, error) {
	reqPath := hostdeps.SanitizePath(in.RemotePath)
	if split := m.host.UploadPayloadSplitBytes(ctx, siteID); split > 0 {
		in.ChunkSize = split
	}
	authScope := m.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileWrite, in.AllowedRoots)
	chunkMaxRetries := fsmanager.DefaultChunkMaxRetries
	if in.ChunkMaxRetries != nil {
		chunkMaxRetries = *in.ChunkMaxRetries
	}
	params := map[string]any{
		"requested_path":     reqPath,
		"file_name":          in.FileName,
		"size_bytes":         in.TotalBytes,
		"create_parents":     in.CreateParents,
		"overwrite":          in.Overwrite,
		"chunk_size":         in.ChunkSize,
		"chunk_max_retries":  chunkMaxRetries,
		"checksum_algorithm": string(in.ChecksumAlgorithm),
		"verify_checksum":    in.ChecksumAlgorithm != fsmanager.ChecksumNone,
		"async":              true,
	}

	fail := func(err error, summary string) (*FileTransferTask, error) {
		if in.StagedFilePath != "" {
			_ = os.Remove(in.StagedFilePath)
		}
		m.host.LogActivityWithDetails(ctx, actor, "file.upload", siteID, reqPath, m.host.DecisionForFileErr(err), m.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    summary,
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     m.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}

	if strings.TrimSpace(in.RemotePath) == "" {
		return fail(fmt.Errorf("%w: path is required", hostdeps.ErrInvalidInput), "Async file upload rejected")
	}
	if strings.TrimSpace(in.StagedFilePath) == "" {
		return fail(fmt.Errorf("%w: staged file is required", hostdeps.ErrInvalidInput), "Async file upload rejected")
	}
	if err := fsmanager.ValidateTransferOptions(fsmanager.TransferOptions{
		ChunkSize:         in.ChunkSize,
		ChunkMaxRetries:   chunkMaxRetries,
		ChecksumAlgorithm: in.ChecksumAlgorithm,
	}); err != nil {
		return fail(fmt.Errorf("%w: %s", hostdeps.ErrInvalidInput, err.Error()), "Async file upload rejected")
	}
	if err := fsmanager.CheckAllowedRoots(in.RemotePath, in.AllowedRoots); err != nil {
		return fail(err, "Async file upload denied")
	}
	site, reason, err := m.validateSiteForTransfer(ctx, siteID, TransferDirectionUpload, in.ChunkSize)
	if err != nil {
		return fail(err, "Async file upload "+reason)
	}
	if !in.Overwrite {
		exists, existsErr := m.host.FilePathExistsWithRoots(ctx, site.ID, in.RemotePath, in.AllowedRoots)
		if existsErr != nil {
			return fail(existsErr, "Async file upload conflict check failed")
		}
		if exists {
			return fail(&fsmanager.Error{Code: "already_exists", Message: "file already exists: " + in.RemotePath}, "Async file upload conflict")
		}
	}

	fileName := strings.TrimSpace(in.FileName)
	if fileName == "" {
		fileName = remoteBaseName(in.RemotePath)
	}
	now := hostdeps.NowRFC3339()
	taskID := hostdeps.NewID("xfer")
	entry := &transferEntry{
		task: FileTransferTask{
			ID:                taskID,
			SiteID:            site.ID,
			SiteName:          site.Name,
			Direction:         TransferDirectionUpload,
			Destination:       TransferDestRemote,
			Status:            TransferStatusQueued,
			FileName:          fileName,
			RemotePath:        in.RemotePath,
			CreateParents:     in.CreateParents,
			Overwrite:         in.Overwrite,
			ChunkSize:         in.ChunkSize,
			ChunkMaxRetries:   chunkMaxRetries,
			ChecksumAlgorithm: in.ChecksumAlgorithm,
			VerifyChecksum:    in.ChecksumAlgorithm != fsmanager.ChecksumNone,
			TotalBytes:        in.TotalBytes,
			TotalChunks:       calcTransferTotalChunks(in.TotalBytes, in.ChunkSize),
			CreatedAt:         now,
			UpdatedAt:         now,
		},
		actor:           actor,
		allowedRoots:    append([]string(nil), in.AllowedRoots...),
		stagedPath:      in.StagedFilePath,
		resumeFileSize:  -1,
		resumeFileMtime: -1,
	}

	snap, err := m.enqueueTransferEntry(site.ID, entry)
	if err != nil {
		return fail(err, "Async file upload rejected during shutdown")
	}

	params["transfer_id"] = taskID
	m.host.LogActivityWithDetails(ctx, actor, "file.upload", site.ID, reqPath, "allow", "queued", &store.ActivityDetails{
		Summary:    "Queued async file upload",
		Params:     params,
		TargetPath: reqPath,
		AuthScope:  authScope,
		Result: map[string]any{
			"transfer_id": taskID,
			"status":      string(snap.Status),
		},
		HighRisk: true,
	})
	return &snap, nil
}

type preparedDownloadPaths struct {
	saveAs          string
	targetLocalPath string
	stagedPath      string
	partPath        string
}

func (m *Manager) prepareDownloadPaths(dest TransferDestination, saveAs, taskID string) (preparedDownloadPaths, string, error) {
	if dest == TransferDestWorkspace {
		safeDest, err := fsmanager.EnsureWithinLocalDir(m.host.DownloadsDir(), saveAs)
		if err != nil {
			return preparedDownloadPaths{}, "destination rejected", err
		}
		return preparedDownloadPaths{
			saveAs:          saveAs,
			targetLocalPath: safeDest,
			partPath:        safeDest + ".noone-" + taskID + ".part",
		}, "", nil
	}
	resolvedSaveAs := remoteBaseName(saveAs)
	stageDir, err := m.EnsureStagingDir()
	if err != nil {
		return preparedDownloadPaths{}, "staging failed", err
	}
	stagedPath := filepath.Join(stageDir, "dl-"+taskID+".bin")
	return preparedDownloadPaths{
		saveAs:     resolvedSaveAs,
		stagedPath: stagedPath,
		partPath:   stagedPath + ".part",
	}, "", nil
}

func (m *Manager) StartFileDownloadTransfer(ctx context.Context, actor hostdeps.Actor, siteID string, in StartDownloadTransferInput) (*FileTransferTask, error) {
	reqPath := hostdeps.SanitizePath(in.RemotePath)
	authScope := m.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileRead, in.AllowedRoots)
	chunkMaxRetries := fsmanager.DefaultChunkMaxRetries
	if in.ChunkMaxRetries != nil {
		chunkMaxRetries = *in.ChunkMaxRetries
	}
	params := map[string]any{
		"requested_path":     reqPath,
		"destination":        string(in.Destination),
		"save_as":            filepath.Base(strings.TrimSpace(in.SaveAs)),
		"chunk_size":         in.ChunkSize,
		"chunk_max_retries":  chunkMaxRetries,
		"checksum_algorithm": string(in.ChecksumAlgorithm),
		"verify_checksum":    in.ChecksumAlgorithm != fsmanager.ChecksumNone,
		"async":              true,
	}

	fail := func(err error, summary string) (*FileTransferTask, error) {
		m.host.LogActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, m.host.DecisionForFileErr(err), m.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    summary,
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     m.host.ErrorResultDetails(err),
		})
		return nil, err
	}

	if strings.TrimSpace(in.RemotePath) == "" {
		return fail(fmt.Errorf("%w: path is required", hostdeps.ErrInvalidInput), "Async file download rejected")
	}
	if in.Destination != TransferDestWorkspace && in.Destination != TransferDestBrowser {
		return fail(fmt.Errorf("%w: destination must be workspace or browser", hostdeps.ErrInvalidInput), "Async file download rejected")
	}
	if err := fsmanager.ValidateTransferOptions(fsmanager.TransferOptions{
		ChunkSize:         in.ChunkSize,
		ChunkMaxRetries:   chunkMaxRetries,
		ChecksumAlgorithm: in.ChecksumAlgorithm,
	}); err != nil {
		return fail(fmt.Errorf("%w: %s", hostdeps.ErrInvalidInput, err.Error()), "Async file download rejected")
	}
	if err := fsmanager.CheckAllowedRoots(in.RemotePath, in.AllowedRoots); err != nil {
		return fail(err, "Async file download denied")
	}
	site, reason, err := m.validateSiteForTransfer(ctx, siteID, TransferDirectionDownload, in.ChunkSize)
	if err != nil {
		return fail(err, "Async file download "+reason)
	}

	fileName := remoteBaseName(in.RemotePath)
	saveAs := strings.TrimSpace(in.SaveAs)
	if saveAs == "" {
		saveAs = fileName
	}
	taskID := hostdeps.NewID("xfer")
	paths, failReason, err := m.prepareDownloadPaths(in.Destination, saveAs, taskID)
	if err != nil {
		return fail(err, "Async file download "+failReason)
	}
	saveAs = paths.saveAs
	targetLocalPath := paths.targetLocalPath
	stagedPath := paths.stagedPath
	partPath := paths.partPath

	now := hostdeps.NowRFC3339()
	entry := &transferEntry{
		task: FileTransferTask{
			ID:                taskID,
			SiteID:            site.ID,
			SiteName:          site.Name,
			Direction:         TransferDirectionDownload,
			Destination:       in.Destination,
			Status:            TransferStatusQueued,
			FileName:          fileName,
			RemotePath:        in.RemotePath,
			SaveAs:            saveAs,
			LocalPath:         targetLocalPath,
			ChunkSize:         in.ChunkSize,
			ChunkMaxRetries:   chunkMaxRetries,
			ChecksumAlgorithm: in.ChecksumAlgorithm,
			VerifyChecksum:    in.ChecksumAlgorithm != fsmanager.ChecksumNone,
			CreatedAt:         now,
			UpdatedAt:         now,
		},
		actor:           actor,
		allowedRoots:    append([]string(nil), in.AllowedRoots...),
		stagedPath:      stagedPath,
		targetLocalPath: targetLocalPath,
		partPath:        partPath,
		resumeFileSize:  -1,
		resumeFileMtime: -1,
	}

	snap, err := m.enqueueTransferEntry(site.ID, entry)
	if err != nil {
		return fail(err, "Async file download rejected during shutdown")
	}

	params["transfer_id"] = taskID
	m.host.LogActivityWithDetails(ctx, actor, "file.download", site.ID, reqPath, "allow", "queued", &store.ActivityDetails{
		Summary:    "Queued async file download",
		Params:     params,
		TargetPath: reqPath,
		AuthScope:  authScope,
		Result: map[string]any{
			"transfer_id": taskID,
			"status":      string(snap.Status),
		},
	})
	return &snap, nil
}
