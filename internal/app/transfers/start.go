package transfers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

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
	authScope := m.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileWrite, in.AllowedRoots)
	chunkMaxRetries := fsmanager.DefaultChunkMaxRetries
	if in.ChunkMaxRetries != nil {
		chunkMaxRetries = *in.ChunkMaxRetries
	}
	conflictPolicy := in.ConflictPolicy
	if conflictPolicy == "" {
		if in.Overwrite {
			conflictPolicy = ConflictOverwrite
		} else {
			conflictPolicy = ConflictAsk
		}
	}
	effectiveOverwrite := conflictPolicy == ConflictOverwrite
	opts := fsmanager.TransferOptions{
		ChunkSize:                    in.ChunkSize,
		RandomChunkSize:              in.RandomChunkSize,
		MinChunkSizeBytes:            in.MinChunkSizeBytes,
		MaxChunkSizeBytes:            in.MaxChunkSizeBytes,
		DelayEnabled:                 in.DelayEnabled,
		MinDelayMS:                   in.MinDelayMS,
		MaxDelayMS:                   in.MaxDelayMS,
		TransportMode:                in.TransportMode,
		MaxRateKiBps:                 in.MaxRateKiBps,
		ChecksumAlgorithm:            in.ChecksumAlgorithm,
		VerifyPerChunk:               in.VerifyPerChunk,
		SeparateHashThresholdBytes:   in.SeparateHashThresholdBytes,
		ChunkMaxRetries:              chunkMaxRetries,
		ChunkTimeoutMS:               in.ChunkTimeoutMS,
		ChunkRetryJitter:             boolPtrOrTrue(in.RetryBackoffJitter),
		AdaptiveChunkDowngrade:       boolPtrOrTrue(in.AdaptiveChunkDowngrade),
		PinUploadEndpoint:            boolPtrOrTrue(in.PinUploadEndpoint),
		NodeAffinityRetries:          intPtrOrDefaultAffinity(in.NodeAffinityRetries),
		RemoteStagingMode:            in.RemoteStagingMode,
		RemoteTempDir:                strings.TrimSpace(in.RemoteTempDir),
		DirectTransferThresholdBytes: in.DirectTransferThresholdBytes,
		PreserveMtime:                in.PreserveMtime,
		SourceMtime:                  in.SourceMtime,
	}
	if in.RetryBackoffBaseMS > 0 {
		opts.ChunkRetryBackoff = time.Duration(in.RetryBackoffBaseMS) * time.Millisecond
	}
	if in.RetryBackoffMaxMS > 0 {
		opts.ChunkRetryMaxBackoff = time.Duration(in.RetryBackoffMaxMS) * time.Millisecond
	}
	effectiveSplitCap := 0
	if split := m.host.UploadPayloadSplitBytes(ctx, siteID); split > 0 {
		effectiveSplitCap = fsmanager.ApplyUploadPayloadSplitCap(&opts, split)
	}
	params := map[string]any{
		"requested_path":      reqPath,
		"file_name":           in.FileName,
		"size_bytes":          in.TotalBytes,
		"create_parents":      in.CreateParents,
		"overwrite":           effectiveOverwrite,
		"conflict_policy":     string(conflictPolicy),
		"chunk_size":          opts.ChunkSize,
		"random_chunk_size":   opts.RandomChunkSize,
		"min_chunk_size":      opts.MinChunkSizeBytes,
		"max_chunk_size":      opts.MaxChunkSizeBytes,
		"delay_enabled":       opts.DelayEnabled,
		"transport_mode":      string(opts.TransportMode),
		"max_rate_kibps":      opts.MaxRateKiBps,
		"chunk_max_retries":   chunkMaxRetries,
		"checksum_algorithm":  string(opts.ChecksumAlgorithm),
		"verify_checksum":     opts.ChecksumAlgorithm != fsmanager.ChecksumNone,
		"verify_per_chunk":    opts.VerifyPerChunk,
		"remote_staging_mode": string(opts.EffectiveStagingMode()),
		"preserve_mtime":      opts.PreserveMtime,
		"persist_on_restart":  in.PersistPartOnRestart,
		"async":               true,
	}
	if effectiveSplitCap > 0 {
		params["effective_split_cap_bytes"] = effectiveSplitCap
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
	if _, err := ParseConflictPolicy(string(conflictPolicy)); err != nil {
		return fail(fmt.Errorf("%w: %s", hostdeps.ErrInvalidInput, err.Error()), "Async file upload rejected")
	}
	if err := fsmanager.ValidateTransferOptions(opts); err != nil {
		return fail(fmt.Errorf("%w: %s", hostdeps.ErrInvalidInput, err.Error()), "Async file upload rejected")
	}
	if err := fsmanager.CheckAllowedRoots(in.RemotePath, in.AllowedRoots); err != nil {
		return fail(err, "Async file upload denied")
	}
	if opts.EffectiveStagingMode() == fsmanager.StagingCustomDir {
		if err := fsmanager.CheckAllowedRoots(opts.RemoteTempDir, in.AllowedRoots); err != nil {
			return fail(err, "Async file upload custom staging dir denied")
		}
	}
	site, reason, err := m.validateSiteForTransfer(ctx, siteID, TransferDirectionUpload, opts.EffectiveMaxChunkBytes())
	if err != nil {
		return fail(err, "Async file upload "+reason)
	}

	targetRemotePath := in.RemotePath
	fileName := strings.TrimSpace(in.FileName)
	if fileName == "" {
		fileName = remoteBaseName(targetRemotePath)
	}
	if conflictPolicy != ConflictOverwrite {
		exists, existsErr := m.host.FilePathExistsWithRoots(ctx, site.ID, targetRemotePath, in.AllowedRoots)
		if existsErr != nil {
			return fail(existsErr, "Async file upload conflict check failed")
		}
		if exists {
			switch conflictPolicy {
			case ConflictAsk:
				return fail(&fsmanager.Error{Code: "already_exists", Message: "file already exists: " + targetRemotePath}, "Async file upload conflict")
			case ConflictSkip:
				if in.StagedFilePath != "" {
					_ = os.Remove(in.StagedFilePath)
				}
				now := hostdeps.NowRFC3339()
				taskID := hostdeps.NewID("xfer")
				skippedTask := FileTransferTask{
					ID:                           taskID,
					SiteID:                       site.ID,
					SiteName:                     site.Name,
					Direction:                    TransferDirectionUpload,
					Destination:                  TransferDestRemote,
					Status:                       TransferStatusCompleted,
					FileName:                     fileName,
					RemotePath:                   targetRemotePath,
					ResolvedRemotePath:           hostdeps.SanitizePath(targetRemotePath),
					CreateParents:                in.CreateParents,
					Overwrite:                    false,
					ConflictPolicy:               conflictPolicy,
					ChunkSize:                    opts.ChunkSize,
					RandomChunkSize:              opts.RandomChunkSize,
					MinChunkSize:                 opts.MinChunkSizeBytes,
					MaxChunkSize:                 opts.MaxChunkSizeBytes,
					DelayEnabled:                 opts.DelayEnabled,
					MinDelayMS:                   opts.MinDelayMS,
					MaxDelayMS:                   opts.MaxDelayMS,
					TransportMode:                opts.TransportMode,
					MaxRateKiBps:                 opts.MaxRateKiBps,
					ChunkMaxRetries:              chunkMaxRetries,
					ChunkTimeoutMS:               opts.ChunkTimeoutMS,
					RetryBackoffBaseMS:           in.RetryBackoffBaseMS,
					RetryBackoffMaxMS:            in.RetryBackoffMaxMS,
					RetryBackoffJitter:           cloneBoolPtr(opts.ChunkRetryJitter),
					AdaptiveChunkDowngrade:       cloneBoolPtr(opts.AdaptiveChunkDowngrade),
					PinUploadEndpoint:            cloneBoolPtr(opts.PinUploadEndpoint),
					NodeAffinityRetries:          cloneIntPtr(opts.NodeAffinityRetries),
					RemoteStagingMode:            opts.EffectiveStagingMode(),
					RemoteTempDir:                opts.RemoteTempDir,
					DirectTransferThresholdBytes: opts.DirectTransferThresholdBytes,
					PersistPartOnRestart:         in.PersistPartOnRestart,
					PreserveMtime:                opts.PreserveMtime,
					SourceMtime:                  opts.SourceMtime,
					EffectiveSplitCapBytes:       effectiveSplitCap,
					ChecksumAlgorithm:            opts.ChecksumAlgorithm,
					VerifyChecksum:               opts.ChecksumAlgorithm != fsmanager.ChecksumNone,
					VerifyPerChunk:               opts.VerifyPerChunk,
					SeparateHashThresholdBytes:   opts.SeparateHashThresholdBytes,
					TotalBytes:                   in.TotalBytes,
					ErrorCode:                    "skipped",
					ErrorMessage:                 "skipped: target file already exists",
					CreatedAt:                    now,
					StartedAt:                    now,
					FinishedAt:                   now,
					UpdatedAt:                    now,
				}
				entry := &transferEntry{task: skippedTask, actor: actor, resumeFileSize: -1, resumeFileMtime: -1}
				m.mu.Lock()
				if m.closed {
					m.mu.Unlock()
					return fail(errors.New("service is shutting down"), "Async file upload rejected during shutdown")
				}
				m.tasks[taskID] = entry
				m.order = append(m.order, taskID)
				m.mu.Unlock()
				m.host.PersistFileTransferSnapshot(skippedTask)
				params["transfer_id"] = taskID
				m.host.LogActivityWithDetails(ctx, actor, "file.upload", site.ID, reqPath, "allow", "skipped", &store.ActivityDetails{
					Summary:    "Skipped async file upload (target exists)",
					Params:     params,
					TargetPath: reqPath,
					AuthScope:  authScope,
					Result:     map[string]any{"transfer_id": taskID, "status": string(skippedTask.Status), "error_code": "skipped"},
					HighRisk:   true,
				})
				return &skippedTask, nil
			case ConflictRename:
				foundSlot := false
				for seq := 1; seq <= 100; seq++ {
					cand := makeRenamedRemotePath(in.RemotePath, seq)
					candExists, candErr := m.host.FilePathExistsWithRoots(ctx, site.ID, cand, in.AllowedRoots)
					if candErr != nil {
						return fail(candErr, "Async file upload conflict rename check failed")
					}
					if !candExists {
						targetRemotePath = cand
						fileName = remoteBaseName(cand)
						foundSlot = true
						break
					}
				}
				if !foundSlot {
					return fail(&fsmanager.Error{Code: "already_exists", Message: "unable to allocate unique filename for: " + in.RemotePath}, "Async file upload rename exhausted")
				}
			}
		}
	}

	now := hostdeps.NowRFC3339()
	taskID := hostdeps.NewID("xfer")
	entry := &transferEntry{
		task: FileTransferTask{
			ID:                           taskID,
			SiteID:                       site.ID,
			SiteName:                     site.Name,
			Direction:                    TransferDirectionUpload,
			Destination:                  TransferDestRemote,
			Status:                       TransferStatusQueued,
			FileName:                     fileName,
			RemotePath:                   targetRemotePath,
			CreateParents:                in.CreateParents,
			Overwrite:                    effectiveOverwrite,
			ConflictPolicy:               conflictPolicy,
			ChunkSize:                    opts.ChunkSize,
			RandomChunkSize:              opts.RandomChunkSize,
			MinChunkSize:                 opts.MinChunkSizeBytes,
			MaxChunkSize:                 opts.MaxChunkSizeBytes,
			DelayEnabled:                 opts.DelayEnabled,
			MinDelayMS:                   opts.MinDelayMS,
			MaxDelayMS:                   opts.MaxDelayMS,
			TransportMode:                opts.TransportMode,
			MaxRateKiBps:                 opts.MaxRateKiBps,
			ChunkMaxRetries:              chunkMaxRetries,
			ChunkTimeoutMS:               opts.ChunkTimeoutMS,
			RetryBackoffBaseMS:           in.RetryBackoffBaseMS,
			RetryBackoffMaxMS:            in.RetryBackoffMaxMS,
			RetryBackoffJitter:           cloneBoolPtr(opts.ChunkRetryJitter),
			AdaptiveChunkDowngrade:       cloneBoolPtr(opts.AdaptiveChunkDowngrade),
			PinUploadEndpoint:            cloneBoolPtr(opts.PinUploadEndpoint),
			NodeAffinityRetries:          cloneIntPtr(opts.NodeAffinityRetries),
			RemoteStagingMode:            opts.EffectiveStagingMode(),
			RemoteTempDir:                opts.RemoteTempDir,
			DirectTransferThresholdBytes: opts.DirectTransferThresholdBytes,
			PersistPartOnRestart:         in.PersistPartOnRestart,
			PreserveMtime:                opts.PreserveMtime,
			SourceMtime:                  opts.SourceMtime,
			EffectiveSplitCapBytes:       effectiveSplitCap,
			ChecksumAlgorithm:            opts.ChecksumAlgorithm,
			VerifyChecksum:               opts.ChecksumAlgorithm != fsmanager.ChecksumNone,
			VerifyPerChunk:               opts.VerifyPerChunk,
			SeparateHashThresholdBytes:   opts.SeparateHashThresholdBytes,
			TotalBytes:                   in.TotalBytes,
			TotalChunks:                  calcTransferEstimatedChunks(in.TotalBytes, opts.ChunkSize, opts.RandomChunkSize, opts.MinChunkSizeBytes, opts.MaxChunkSizeBytes),
			CreatedAt:                    now,
			UpdatedAt:                    now,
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
	conflictPolicy := in.ConflictPolicy
	if conflictPolicy == "" {
		conflictPolicy = ConflictOverwrite
	}
	opts := fsmanager.TransferOptions{
		ChunkSize:                  in.ChunkSize,
		RandomChunkSize:            in.RandomChunkSize,
		MinChunkSizeBytes:          in.MinChunkSizeBytes,
		MaxChunkSizeBytes:          in.MaxChunkSizeBytes,
		DelayEnabled:               in.DelayEnabled,
		MinDelayMS:                 in.MinDelayMS,
		MaxDelayMS:                 in.MaxDelayMS,
		TransportMode:              in.TransportMode,
		MaxRateKiBps:               in.MaxRateKiBps,
		ChecksumAlgorithm:          in.ChecksumAlgorithm,
		VerifyPerChunk:             in.VerifyPerChunk,
		SeparateHashThresholdBytes: in.SeparateHashThresholdBytes,
		ChunkMaxRetries:            chunkMaxRetries,
		ChunkTimeoutMS:             in.ChunkTimeoutMS,
		ChunkRetryJitter:           boolPtrOrTrue(in.RetryBackoffJitter),
		AdaptiveChunkDowngrade:     boolPtrOrTrue(in.AdaptiveChunkDowngrade),
		PreserveMtime:              in.PreserveMtime,
	}
	if in.RetryBackoffBaseMS > 0 {
		opts.ChunkRetryBackoff = time.Duration(in.RetryBackoffBaseMS) * time.Millisecond
	}
	if in.RetryBackoffMaxMS > 0 {
		opts.ChunkRetryMaxBackoff = time.Duration(in.RetryBackoffMaxMS) * time.Millisecond
	}
	params := map[string]any{
		"requested_path":     reqPath,
		"destination":        string(in.Destination),
		"save_as":            filepath.Base(strings.TrimSpace(in.SaveAs)),
		"conflict_policy":    string(conflictPolicy),
		"chunk_size":         opts.ChunkSize,
		"random_chunk_size":  opts.RandomChunkSize,
		"delay_enabled":      opts.DelayEnabled,
		"transport_mode":     string(opts.TransportMode),
		"max_rate_kibps":     opts.MaxRateKiBps,
		"chunk_max_retries":  chunkMaxRetries,
		"checksum_algorithm": string(opts.ChecksumAlgorithm),
		"verify_checksum":    opts.ChecksumAlgorithm != fsmanager.ChecksumNone,
		"verify_per_chunk":   opts.VerifyPerChunk,
		"preserve_mtime":     opts.PreserveMtime,
		"persist_on_restart": in.PersistPartOnRestart,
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
	if _, err := ParseConflictPolicy(string(conflictPolicy)); err != nil {
		return fail(fmt.Errorf("%w: %s", hostdeps.ErrInvalidInput, err.Error()), "Async file download rejected")
	}
	if err := fsmanager.ValidateTransferOptions(opts); err != nil {
		return fail(fmt.Errorf("%w: %s", hostdeps.ErrInvalidInput, err.Error()), "Async file download rejected")
	}
	if err := fsmanager.CheckAllowedRoots(in.RemotePath, in.AllowedRoots); err != nil {
		return fail(err, "Async file download denied")
	}
	site, reason, err := m.validateSiteForTransfer(ctx, siteID, TransferDirectionDownload, opts.EffectiveMaxChunkBytes())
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
	if in.Destination == TransferDestWorkspace && conflictPolicy != ConflictOverwrite {
		if _, statErr := os.Stat(paths.targetLocalPath); statErr == nil {
			switch conflictPolicy {
			case ConflictAsk:
				return fail(&fsmanager.Error{Code: "already_exists", Message: "local file already exists: " + paths.saveAs}, "Async file download conflict")
			case ConflictSkip:
				now := hostdeps.NowRFC3339()
				var existingSize int64
				if fi, err := os.Stat(paths.targetLocalPath); err == nil {
					existingSize = fi.Size()
				}
				skippedTask := FileTransferTask{
					ID:                         taskID,
					SiteID:                     site.ID,
					SiteName:                   site.Name,
					Direction:                  TransferDirectionDownload,
					Destination:                in.Destination,
					Status:                     TransferStatusCompleted,
					FileName:                   fileName,
					RemotePath:                 in.RemotePath,
					SaveAs:                     paths.saveAs,
					LocalPath:                  paths.targetLocalPath,
					ConflictPolicy:             conflictPolicy,
					ChunkSize:                  opts.ChunkSize,
					RandomChunkSize:            opts.RandomChunkSize,
					MinChunkSize:               opts.MinChunkSizeBytes,
					MaxChunkSize:               opts.MaxChunkSizeBytes,
					DelayEnabled:               opts.DelayEnabled,
					MinDelayMS:                 opts.MinDelayMS,
					MaxDelayMS:                 opts.MaxDelayMS,
					TransportMode:              opts.TransportMode,
					MaxRateKiBps:               opts.MaxRateKiBps,
					ChunkMaxRetries:            chunkMaxRetries,
					ChunkTimeoutMS:             opts.ChunkTimeoutMS,
					RetryBackoffBaseMS:         in.RetryBackoffBaseMS,
					RetryBackoffMaxMS:          in.RetryBackoffMaxMS,
					RetryBackoffJitter:         cloneBoolPtr(opts.ChunkRetryJitter),
					AdaptiveChunkDowngrade:     cloneBoolPtr(opts.AdaptiveChunkDowngrade),
					PersistPartOnRestart:       in.PersistPartOnRestart,
					PreserveMtime:              opts.PreserveMtime,
					ChecksumAlgorithm:          opts.ChecksumAlgorithm,
					VerifyChecksum:             opts.ChecksumAlgorithm != fsmanager.ChecksumNone,
					VerifyPerChunk:             opts.VerifyPerChunk,
					SeparateHashThresholdBytes: opts.SeparateHashThresholdBytes,
					TotalBytes:                 existingSize,
					ArtifactAvailable:          true,
					ErrorCode:                  "skipped",
					ErrorMessage:               "skipped: local file already exists",
					CreatedAt:                  now,
					StartedAt:                  now,
					FinishedAt:                 now,
					UpdatedAt:                  now,
				}
				entry := &transferEntry{task: skippedTask, actor: actor, targetLocalPath: paths.targetLocalPath, resumeFileSize: -1, resumeFileMtime: -1}
				m.mu.Lock()
				if m.closed {
					m.mu.Unlock()
					return fail(errors.New("service is shutting down"), "Async file download rejected during shutdown")
				}
				m.tasks[taskID] = entry
				m.order = append(m.order, taskID)
				m.mu.Unlock()
				m.host.PersistFileTransferSnapshot(skippedTask)
				params["transfer_id"] = taskID
				m.host.LogActivityWithDetails(ctx, actor, "file.download", site.ID, reqPath, "allow", "skipped", &store.ActivityDetails{
					Summary:    "Skipped async file download (local file exists)",
					Params:     params,
					TargetPath: reqPath,
					AuthScope:  authScope,
					Result:     map[string]any{"transfer_id": taskID, "status": string(skippedTask.Status), "error_code": "skipped"},
				})
				return &skippedTask, nil
			case ConflictRename:
				foundSlot := false
				for seq := 1; seq <= 100; seq++ {
					candSaveAs := makeRenamedLocalSaveAs(saveAs, seq)
					candPaths, _, candErr := m.prepareDownloadPaths(in.Destination, candSaveAs, taskID)
					if candErr != nil {
						continue
					}
					if _, err := os.Stat(candPaths.targetLocalPath); errors.Is(err, os.ErrNotExist) {
						paths = candPaths
						foundSlot = true
						break
					}
				}
				if !foundSlot {
					return fail(&fsmanager.Error{Code: "already_exists", Message: "unable to allocate unique local filename for: " + saveAs}, "Async file download rename exhausted")
				}
			}
		}
	}
	saveAs = paths.saveAs
	targetLocalPath := paths.targetLocalPath
	stagedPath := paths.stagedPath
	partPath := paths.partPath

	now := hostdeps.NowRFC3339()
	entry := &transferEntry{
		task: FileTransferTask{
			ID:                         taskID,
			SiteID:                     site.ID,
			SiteName:                   site.Name,
			Direction:                  TransferDirectionDownload,
			Destination:                in.Destination,
			Status:                     TransferStatusQueued,
			FileName:                   fileName,
			RemotePath:                 in.RemotePath,
			SaveAs:                     saveAs,
			LocalPath:                  targetLocalPath,
			ConflictPolicy:             conflictPolicy,
			ChunkSize:                  opts.ChunkSize,
			RandomChunkSize:            opts.RandomChunkSize,
			MinChunkSize:               opts.MinChunkSizeBytes,
			MaxChunkSize:               opts.MaxChunkSizeBytes,
			DelayEnabled:               opts.DelayEnabled,
			MinDelayMS:                 opts.MinDelayMS,
			MaxDelayMS:                 opts.MaxDelayMS,
			TransportMode:              opts.TransportMode,
			MaxRateKiBps:               opts.MaxRateKiBps,
			ChunkMaxRetries:            chunkMaxRetries,
			ChunkTimeoutMS:             opts.ChunkTimeoutMS,
			RetryBackoffBaseMS:         in.RetryBackoffBaseMS,
			RetryBackoffMaxMS:          in.RetryBackoffMaxMS,
			RetryBackoffJitter:         cloneBoolPtr(opts.ChunkRetryJitter),
			AdaptiveChunkDowngrade:     cloneBoolPtr(opts.AdaptiveChunkDowngrade),
			PersistPartOnRestart:       in.PersistPartOnRestart,
			PreserveMtime:              opts.PreserveMtime,
			ChecksumAlgorithm:          opts.ChecksumAlgorithm,
			VerifyChecksum:             opts.ChecksumAlgorithm != fsmanager.ChecksumNone,
			VerifyPerChunk:             opts.VerifyPerChunk,
			SeparateHashThresholdBytes: opts.SeparateHashThresholdBytes,
			CreatedAt:                  now,
			UpdatedAt:                  now,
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
