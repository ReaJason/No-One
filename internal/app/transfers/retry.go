package transfers

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

func (m *Manager) acquireRetryEntryLocked(ctx context.Context, actor hostdeps.Actor, siteID, cleanTaskID, taskID string) (*transferEntry, string, error) {
	entry := m.tasks[cleanTaskID]
	if entry == nil || entry.task.SiteID != siteID {
		m.mu.Unlock()
		m.host.LogActivityWithDetails(ctx, actor, "file.upload", siteID, "", "deny", "not_found", &store.ActivityDetails{
			Summary: "Retry file transfer failed",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  m.host.ErrorResultDetails(store.ErrNotFound),
		})
		return nil, "", store.ErrNotFound
	}
	action := "file.upload"
	if entry.task.Direction == TransferDirectionDownload {
		action = "file.download"
	}
	if entry.task.Status == TransferStatusQueued || entry.task.Status == TransferStatusRunning {
		remotePath := entry.task.RemotePath
		m.mu.Unlock()
		err := fmt.Errorf("%w: active transfer cannot be retried", store.ErrConflict)
		m.host.LogActivityWithDetails(ctx, actor, action, siteID, hostdeps.SanitizePath(remotePath), "deny", m.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Retry file transfer rejected",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  m.host.ErrorResultDetails(err),
		})
		return nil, action, err
	}
	if entry.inFlight && entry.workerDone != nil {
		doneCh := entry.workerDone
		m.mu.Unlock()
		if !waitWorkerStop(ctx, doneCh, 2*time.Second) {
			err := fmt.Errorf("%w: transfer is still stopping; try again shortly", store.ErrConflict)
			m.host.LogActivityWithDetails(ctx, actor, action, siteID, "", "deny", m.host.ErrorCodeOf(err), &store.ActivityDetails{
				Summary: "Retry file transfer rejected",
				Params:  map[string]any{"transfer_id": taskID},
				Result:  m.host.ErrorResultDetails(err),
			})
			return nil, action, err
		}
		m.mu.Lock()
		entry = m.tasks[cleanTaskID]
		if entry == nil || entry.deleted || entry.task.SiteID != siteID {
			m.mu.Unlock()
			return nil, action, store.ErrNotFound
		}
		if entry.inFlight || entry.task.Status == TransferStatusQueued || entry.task.Status == TransferStatusRunning {
			remotePath := entry.task.RemotePath
			m.mu.Unlock()
			err := fmt.Errorf("%w: active transfer cannot be retried", store.ErrConflict)
			m.host.LogActivityWithDetails(ctx, actor, action, siteID, hostdeps.SanitizePath(remotePath), "deny", m.host.ErrorCodeOf(err), &store.ActivityDetails{
				Summary: "Retry file transfer rejected",
				Params:  map[string]any{"transfer_id": taskID},
				Result:  m.host.ErrorResultDetails(err),
			})
			return nil, action, err
		}
	}
	return entry, action, nil
}

func (m *Manager) validateRetryOptionsLocked(ctx context.Context, actor hostdeps.Actor, site *store.Site, entry *transferEntry, action, taskID string, in RetryTransferInput) (nextChunkSize, nextChunkMaxRetries int, nextAlgo fsmanager.ChecksumAlgorithm, err error) {
	nextChunkSize = entry.task.ChunkSize
	if in.ChunkSize != nil {
		nextChunkSize = *in.ChunkSize
	}
	nextChunkMaxRetries = entry.task.ChunkMaxRetries
	if in.ChunkMaxRetries != nil {
		nextChunkMaxRetries = *in.ChunkMaxRetries
	}
	nextAlgo = entry.task.ChecksumAlgorithm
	if in.ChecksumAlgorithm != nil {
		nextAlgo = *in.ChecksumAlgorithm
	}
	if err := fsmanager.ValidateTransferOptions(fsmanager.TransferOptions{
		ChunkSize:         nextChunkSize,
		ChunkMaxRetries:   nextChunkMaxRetries,
		ChecksumAlgorithm: nextAlgo,
	}); err != nil {
		remotePath := entry.task.RemotePath
		m.mu.Unlock()
		invErr := fmt.Errorf("%w: %s", hostdeps.ErrInvalidInput, err.Error())
		m.host.LogActivityWithDetails(ctx, actor, action, site.ID, hostdeps.SanitizePath(remotePath), "deny", m.host.ErrorCodeOf(invErr), &store.ActivityDetails{
			Summary: "Retry file transfer rejected",
			Params:  map[string]any{"transfer_id": taskID, "chunk_size": nextChunkSize, "chunk_max_retries": nextChunkMaxRetries, "checksum_algorithm": string(nextAlgo)},
			Result:  m.host.ErrorResultDetails(invErr),
		})
		return 0, 0, "", invErr
	}
	if err := ValidateTransferCarrierForSite(site, entry.task.Direction, nextChunkSize); err != nil {
		remotePath := entry.task.RemotePath
		m.mu.Unlock()
		m.host.LogActivityWithDetails(ctx, actor, action, site.ID, hostdeps.SanitizePath(remotePath), "deny", m.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Retry file transfer exceeds traffic carrier limit",
			Params:  map[string]any{"transfer_id": taskID, "chunk_size": nextChunkSize, "checksum_algorithm": string(nextAlgo)},
			Result:  m.host.ErrorResultDetails(err),
		})
		return 0, 0, "", err
	}
	return nextChunkSize, nextChunkMaxRetries, nextAlgo, nil
}

func (m *Manager) preflightRetryUploadLocked(ctx context.Context, actor hostdeps.Actor, site *store.Site, entry *transferEntry, action, cleanTaskID, taskID string) (*transferEntry, error) {
	stagedPath := entry.stagedPath
	remotePath := entry.task.RemotePath
	overwrite := entry.task.Overwrite
	allowedRoots := append([]string(nil), entry.allowedRoots...)
	if stagedPath == "" {
		m.mu.Unlock()
		err := fmt.Errorf("%w: upload payload is no longer available for retry; select the file again", store.ErrConflict)
		m.host.LogActivityWithDetails(ctx, actor, action, site.ID, hostdeps.SanitizePath(remotePath), "deny", m.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Retry file upload rejected",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  m.host.ErrorResultDetails(err),
		})
		return nil, err
	}
	m.mu.Unlock()

	if _, statErr := os.Stat(stagedPath); statErr != nil {
		m.mu.Lock()
		if cur := m.tasks[cleanTaskID]; cur == entry && cur.stagedPath == stagedPath {
			cur.stagedPath = ""
			cur.task.CanRetry = false
		}
		m.mu.Unlock()
		err := fmt.Errorf("%w: upload payload is no longer available for retry; select the file again", store.ErrConflict)
		m.host.LogActivityWithDetails(ctx, actor, action, site.ID, hostdeps.SanitizePath(remotePath), "deny", m.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Retry file upload rejected",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  m.host.ErrorResultDetails(err),
		})
		return nil, err
	}
	if !overwrite {
		exists, existsErr := m.host.FilePathExistsWithRoots(ctx, site.ID, remotePath, allowedRoots)
		if existsErr != nil {
			m.host.LogActivityWithDetails(ctx, actor, action, site.ID, hostdeps.SanitizePath(remotePath), m.host.DecisionForFileErr(existsErr), m.host.ErrorCodeOf(existsErr), &store.ActivityDetails{
				Summary: "Retry file upload conflict check failed",
				Params:  map[string]any{"transfer_id": taskID},
				Result:  m.host.ErrorResultDetails(existsErr),
			})
			return nil, existsErr
		}
		if exists {
			conflictErr := &fsmanager.Error{Code: "already_exists", Message: "file already exists: " + remotePath}
			m.host.LogActivityWithDetails(ctx, actor, action, site.ID, hostdeps.SanitizePath(remotePath), "allow", conflictErr.Code, &store.ActivityDetails{
				Summary: "Retry file upload conflict",
				Params:  map[string]any{"transfer_id": taskID},
				Result:  m.host.ErrorResultDetails(conflictErr),
			})
			return nil, conflictErr
		}
	}

	m.mu.Lock()
	entry = m.tasks[cleanTaskID]
	if entry == nil || entry.deleted || entry.task.SiteID != site.ID {
		m.mu.Unlock()
		return nil, store.ErrNotFound
	}
	if entry.inFlight || entry.task.Status == TransferStatusQueued || entry.task.Status == TransferStatusRunning {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: active transfer cannot be retried", store.ErrConflict)
	}
	return entry, nil
}

func (m *Manager) prepareRetryCheckpointLocked(entry *transferEntry, restart bool) (removePaths []string, abortTargets []remoteUploadAbortTarget, err error) {
	if entry.task.Direction == TransferDirectionDownload && entry.task.Destination == TransferDestBrowser {
		stageDir, err := m.EnsureStagingDir()
		if err != nil {
			return nil, nil, err
		}
		if entry.stagedPath == "" {
			entry.stagedPath = filepath.Join(stageDir, "dl-"+entry.task.ID+".bin")
		}
		if entry.partPath == "" {
			entry.partPath = entry.stagedPath + ".part"
		}
	} else if entry.task.Direction == TransferDirectionDownload && entry.partPath == "" && entry.targetLocalPath != "" {
		entry.partPath = entry.targetLocalPath + ".noone-" + entry.task.ID + ".part"
	}

	if restart {
		if entry.task.Direction == TransferDirectionUpload && entry.hasRemoteUpload && entry.uploadID != "" {
			abortTargets = append(abortTargets, remoteUploadAbortTarget{
				siteID:       entry.task.SiteID,
				uploadID:     entry.uploadID,
				allowedRoots: append([]string(nil), entry.allowedRoots...),
			})
			entry.hasRemoteUpload = false
			entry.uploadID = ""
		}
		if entry.task.Direction == TransferDirectionDownload && entry.partPath != "" {
			removePaths = append(removePaths, entry.partPath)
		}
		resetEntryCheckpointLocked(entry)
		return removePaths, abortTargets, nil
	}
	if entry.task.Direction == TransferDirectionDownload && entry.resumeOffset > 0 {
		if entry.partPath == "" {
			resetEntryCheckpointLocked(entry)
		} else if fi, statErr := os.Lstat(entry.partPath); statErr != nil || fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() || fi.Size() <= 0 {
			resetEntryCheckpointLocked(entry)
		}
	}
	return nil, nil, nil
}

func applyRetryQueueStateLocked(entry *transferEntry, actor hostdeps.Actor, nextChunkSize, nextChunkMaxRetries int, nextAlgo fsmanager.ChecksumAlgorithm) (resuming bool, resumedOffset int64) {
	resuming = entry.resumeOffset > 0
	resumedOffset = entry.resumeOffset

	now := hostdeps.NowRFC3339()
	entry.actor = actor
	entry.task.ChunkSize = nextChunkSize
	entry.task.ChunkMaxRetries = nextChunkMaxRetries
	entry.task.ChecksumAlgorithm = nextAlgo
	entry.task.VerifyChecksum = nextAlgo != fsmanager.ChecksumNone
	entry.task.Status = TransferStatusQueued
	entry.task.ErrorCode = ""
	entry.task.ErrorMessage = ""
	entry.task.StartedAt = ""
	entry.task.FinishedAt = ""
	entry.task.UpdatedAt = now
	entry.task.SpeedBytesPerSec = 0
	entry.task.Checksum = ""
	entry.task.SHA256 = ""
	entry.task.MD5 = ""
	entry.task.ChecksumVerified = false
	entry.task.ArtifactAvailable = false
	entry.task.CanRetry = false
	entry.task.Resumable = false
	entry.task.RetryCount = 0

	if resuming {
		entry.task.TransferredBytes = entry.resumeOffset
		entry.task.CompletedChunks = entry.resumeCompletedChunks
		entry.task.ResumeOffset = entry.resumeOffset
		if entry.task.Direction == TransferDirectionUpload {
			rem := max(entry.task.TotalBytes-entry.resumeOffset, 0)
			if rem == 0 {
				entry.task.TotalChunks = max(entry.resumeCompletedChunks, 1)
			} else {
				entry.task.TotalChunks = entry.resumeCompletedChunks + calcTransferTotalChunks(rem, nextChunkSize)
			}
		} else if entry.resumeFileSize > 0 {
			entry.task.TotalBytes = entry.resumeFileSize
			rem := max(entry.resumeFileSize-entry.resumeOffset, 0)
			if rem == 0 {
				entry.task.TotalChunks = max(entry.resumeCompletedChunks, 1)
			} else {
				entry.task.TotalChunks = entry.resumeCompletedChunks + calcTransferTotalChunks(rem, nextChunkSize)
			}
		}
		return resuming, resumedOffset
	}
	entry.task.TransferredBytes = 0
	entry.task.CompletedChunks = 0
	entry.task.ResumeOffset = 0
	if entry.task.Direction == TransferDirectionUpload {
		entry.task.TotalChunks = calcTransferTotalChunks(entry.task.TotalBytes, nextChunkSize)
	} else {
		entry.task.TotalBytes = 0
		entry.task.TotalChunks = 0
	}
	return resuming, resumedOffset
}

func (m *Manager) RetryFileTransfer(ctx context.Context, actor hostdeps.Actor, siteID, taskID string, in RetryTransferInput) (*FileTransferTask, error) {
	site, err := m.host.Store().GetSite(ctx, siteID)
	if err != nil {
		m.host.LogActivityWithDetails(ctx, actor, "file.upload", siteID, "", "deny", m.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Retry file transfer failed",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  m.host.ErrorResultDetails(err),
		})
		return nil, err
	}
	if site.ArchivedAt != nil {
		m.host.LogActivityWithDetails(ctx, actor, "file.upload", siteID, "", "deny", m.host.ErrorCodeOf(hostdeps.ErrSiteArchived), &store.ActivityDetails{
			Summary: "Retry file transfer denied for archived site",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  m.host.ErrorResultDetails(hostdeps.ErrSiteArchived),
		})
		return nil, hostdeps.ErrSiteArchived
	}

	cleanTaskID := strings.TrimSpace(taskID)
	m.mu.Lock()
	entry, action, err := m.acquireRetryEntryLocked(ctx, actor, siteID, cleanTaskID, taskID)
	if err != nil {
		return nil, err
	}
	nextChunkSize, nextChunkMaxRetries, nextAlgo, err := m.validateRetryOptionsLocked(ctx, actor, site, entry, action, taskID, in)
	if err != nil {
		return nil, err
	}
	if entry.task.Direction == TransferDirectionUpload {
		entry, err = m.preflightRetryUploadLocked(ctx, actor, site, entry, action, cleanTaskID, taskID)
		if err != nil {
			return nil, err
		}
	}
	removePaths, abortTargets, err := m.prepareRetryCheckpointLocked(entry, in.Restart)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	resuming, resumedOffset := applyRetryQueueStateLocked(entry, actor, nextChunkSize, nextChunkMaxRetries, nextAlgo)
	m.dispatchSiteLocked(site.ID)
	snap, artifactPath := m.snapshotEntryNoStatLocked(entry)
	m.mu.Unlock()

	for _, p := range removePaths {
		_ = os.Remove(p)
	}
	m.abortRemoteUploads(abortTargets)
	hydrateArtifactAvailability(&snap, artifactPath)
	m.host.PersistFileTransferSnapshot(snap)

	retryParams := map[string]any{
		"transfer_id":        snap.ID,
		"chunk_size":         snap.ChunkSize,
		"chunk_max_retries":  snap.ChunkMaxRetries,
		"checksum_algorithm": string(snap.ChecksumAlgorithm),
		"restart":            in.Restart,
		"resumed":            resuming,
	}
	if resuming {
		retryParams["resume_offset"] = resumedOffset
	}
	m.host.LogActivityWithDetails(ctx, actor, action, site.ID, hostdeps.SanitizePath(snap.RemotePath), "allow", "queued", &store.ActivityDetails{
		Summary:    "Retried async file transfer",
		Params:     retryParams,
		TargetPath: hostdeps.SanitizePath(snap.RemotePath),
		Result:     map[string]any{"status": string(snap.Status)},
		HighRisk:   snap.Direction == TransferDirectionUpload,
	})
	return &snap, nil
}
