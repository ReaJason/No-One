package transfers

import (
	"context"
	"errors"
	"os"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

type entryRunSpec struct {
	siteID                string
	taskID                string
	direction             TransferDirection
	destination           TransferDestination
	remotePath            string
	createParents         bool
	overwrite             bool
	stagedPath            string
	targetLocalPath       string
	partPath              string
	uploadID              string
	resumeOffset          int64
	resumeCompletedChunks int
	resumeFileSize        int64
	resumeFileMtime       int64
	opts                  fsmanager.TransferOptions
	actor                 hostdeps.Actor
	allowedRoots          []string
}

func (m *Manager) snapshotEntryRunSpec(entry *transferEntry) entryRunSpec {
	m.mu.Lock()
	defer m.mu.Unlock()
	return entryRunSpec{
		siteID:                entry.task.SiteID,
		taskID:                entry.task.ID,
		direction:             entry.task.Direction,
		destination:           entry.task.Destination,
		remotePath:            entry.task.RemotePath,
		createParents:         entry.task.CreateParents,
		overwrite:             entry.task.Overwrite,
		stagedPath:            entry.stagedPath,
		targetLocalPath:       entry.targetLocalPath,
		partPath:              entry.partPath,
		uploadID:              entry.uploadID,
		resumeOffset:          entry.resumeOffset,
		resumeCompletedChunks: entry.resumeCompletedChunks,
		resumeFileSize:        entry.resumeFileSize,
		resumeFileMtime:       entry.resumeFileMtime,
		opts:                  entry.task.ToFSManagerOptions(),
		actor:                 entry.actor,
		allowedRoots:          append([]string(nil), entry.allowedRoots...),
	}
}

func (m *Manager) makeChunkEventCallback(entry *transferEntry) func(fsmanager.TransferChunkEvent) {
	return func(ev fsmanager.TransferChunkEvent) {
		m.mu.Lock()
		if !entry.deleted && entry.task.Status == TransferStatusRunning {
			entry.task.ChunkEvents = appendBoundedChunkEvent(entry.task.ChunkEvents, ev)
			if ev.Size > 0 {
				entry.task.EffectiveChunkSize = ev.Size
			}
			if ev.Status == "node_mismatch" {
				entry.task.NodeAffinityMismatches++
			}
		}
		m.mu.Unlock()
	}
}

func (m *Manager) makeCheckpointCallback(entry *transferEntry, direction TransferDirection) func(fsmanager.TransferCheckpoint) {
	return func(cp fsmanager.TransferCheckpoint) {
		m.mu.Lock()
		if !entry.deleted && entry.task.Status == TransferStatusRunning {
			entry.resumeOffset = cp.Offset
			entry.resumeCompletedChunks = cp.CompletedChunks
			if cp.TotalBytes > 0 {
				entry.resumeFileSize = cp.TotalBytes
			}
			if cp.FileMtime > 0 {
				entry.resumeFileMtime = cp.FileMtime
			}
			if cp.ResolvedPath != "" {
				entry.task.ResolvedRemotePath = hostdeps.SanitizePath(cp.ResolvedPath)
			}
			if direction == TransferDirectionUpload && cp.Offset > 0 {
				entry.hasRemoteUpload = true
			}
		}
		m.mu.Unlock()
	}
}

func (m *Manager) makeProgressCallback(entry *transferEntry) func(fsmanager.TransferProgress) {
	return func(p fsmanager.TransferProgress) {
		now := hostdeps.NowRFC3339()
		m.mu.Lock()
		if !entry.deleted && entry.task.Status == TransferStatusRunning {
			entry.task.TransferredBytes = p.TransferredBytes
			if p.TotalBytes >= 0 {
				entry.task.TotalBytes = p.TotalBytes
			}
			entry.task.CompletedChunks = p.CompletedChunks
			entry.task.TotalChunks = p.TotalChunks
			entry.task.RetryCount = p.RetryCount
			entry.resumedBaseBytes = p.ResumedFromBytes
			entry.task.ResumeOffset = p.ResumedFromBytes
			elapsed := time.Since(entry.startedMono).Seconds()
			deltaBytes := p.TransferredBytes - entry.resumedBaseBytes
			if deltaBytes < 0 {
				deltaBytes = p.TransferredBytes
			}
			if elapsed > 0.05 && deltaBytes > 0 {
				entry.task.SpeedBytesPerSec = int64(float64(deltaBytes) / elapsed)
			}
			entry.task.UpdatedAt = now
		}
		m.mu.Unlock()
	}
}

type entryTransferResult struct {
	site          *store.Site
	cli           *fsmanager.Client
	cancelClient  context.CancelFunc
	upResp        *fsmanager.UploadResponse
	dlResp        *fsmanager.DownloadResponse
	uploadStarted bool
}

func (m *Manager) executeEntryTransfer(
	ctx context.Context,
	spec entryRunSpec,
	opts fsmanager.TransferOptions,
	onProgress func(fsmanager.TransferProgress),
) (entryTransferResult, error) {
	site, cli, cancelClient, clientErr := m.host.NewFSClient(ctx, spec.siteID)
	if clientErr != nil {
		return entryTransferResult{site: site}, clientErr
	}
	res := entryTransferResult{
		site:         site,
		cli:          cli,
		cancelClient: cancelClient,
	}
	if spec.direction == TransferDirectionUpload {
		upResp, runErr := cli.UploadFileWithOptionsContext(ctx, spec.remotePath, spec.stagedPath, spec.createParents, opts, spec.allowedRoots, onProgress)
		res.upResp = upResp
		res.uploadStarted = true
		return res, runErr
	}
	destPath := spec.targetLocalPath
	if spec.destination == TransferDestBrowser {
		destPath = spec.stagedPath
	}
	dlResp, runErr := cli.DownloadToFileWithOptionsContext(ctx, spec.remotePath, destPath, opts, spec.allowedRoots, onProgress)
	res.dlResp = dlResp
	return res, runErr
}

func applyCompletedEntryLocked(entry *transferEntry, spec entryRunSpec, now string, upResp *fsmanager.UploadResponse, dlResp *fsmanager.DownloadResponse) []string {
	entry.task.Status = TransferStatusCompleted
	entry.task.FinishedAt = now
	entry.task.UpdatedAt = now
	entry.task.ErrorCode = ""
	entry.task.ErrorMessage = ""
	elapsed := time.Since(entry.startedMono).Seconds()
	var removeFiles []string

	if spec.direction == TransferDirectionUpload && upResp != nil {
		entry.task.ResolvedRemotePath = hostdeps.SanitizePath(upResp.ResolvedPath)
		entry.task.TotalBytes = upResp.ReceivedBytes
		entry.task.TransferredBytes = upResp.ReceivedBytes
		entry.task.CompletedChunks = upResp.Chunks
		entry.task.TotalChunks = upResp.Chunks
		entry.task.ChecksumAlgorithm = upResp.ChecksumAlgorithm
		entry.task.Checksum = upResp.Checksum
		entry.task.SHA256 = upResp.SHA256
		entry.task.MD5 = upResp.MD5
		entry.task.ChecksumVerified = upResp.ChecksumVerified
		entry.task.RetryCount = upResp.ChunkRetries
		entry.task.NodeAffinityMismatches = upResp.NodeAffinityMismatches
		if upResp.EffectiveChunkSize > 0 {
			entry.task.EffectiveChunkSize = upResp.EffectiveChunkSize
		}
		entry.task.ArtifactAvailable = false
		entry.task.CanRetry = false
		deltaBytes := upResp.ReceivedBytes - upResp.ResumedFromBytes
		if deltaBytes <= 0 {
			deltaBytes = upResp.ReceivedBytes
		}
		if elapsed > 0.01 && deltaBytes > 0 {
			entry.task.SpeedBytesPerSec = int64(float64(deltaBytes) / elapsed)
		}
		entry.hasRemoteUpload = false
		entry.uploadID = ""
		resetEntryCheckpointLocked(entry)
		if entry.stagedPath != "" {
			removeFiles = append(removeFiles, entry.stagedPath)
			entry.stagedPath = ""
		}
		return removeFiles
	}
	if spec.direction == TransferDirectionDownload && dlResp != nil {
		entry.task.ResolvedRemotePath = hostdeps.SanitizePath(dlResp.ResolvedPath)
		entry.task.TotalBytes = dlResp.FileSize
		entry.task.TransferredBytes = dlResp.FileSize
		entry.task.CompletedChunks = dlResp.Chunks
		entry.task.TotalChunks = dlResp.Chunks
		entry.task.ChecksumAlgorithm = dlResp.ChecksumAlgorithm
		entry.task.Checksum = dlResp.Checksum
		entry.task.SHA256 = dlResp.SHA256
		entry.task.MD5 = dlResp.MD5
		entry.task.ChecksumVerified = dlResp.ChecksumVerified
		entry.task.RetryCount = dlResp.ChunkRetries
		if dlResp.EffectiveChunkSize > 0 {
			entry.task.EffectiveChunkSize = dlResp.EffectiveChunkSize
		}
		entry.task.ArtifactAvailable = true
		entry.task.CanRetry = true
		resetEntryCheckpointLocked(entry)
		if spec.destination == TransferDestWorkspace {
			entry.task.LocalPath = dlResp.LocalPath
		}
		deltaBytes := dlResp.FileSize - dlResp.ResumedFromBytes
		if deltaBytes <= 0 {
			deltaBytes = dlResp.FileSize
		}
		if elapsed > 0.01 && deltaBytes > 0 {
			entry.task.SpeedBytesPerSec = int64(float64(deltaBytes) / elapsed)
		}
	}
	return removeFiles
}

func applyCanceledEntryLocked(entry *transferEntry, spec entryRunSpec, now string, cli *fsmanager.Client, uploadStarted bool) (removeFiles []string, shouldAbortRemote bool) {
	entry.task.Status = TransferStatusCanceled
	if entry.task.ErrorCode == "" {
		entry.task.ErrorCode = "canceled"
	}
	if entry.task.ErrorMessage == "" {
		entry.task.ErrorMessage = "transfer canceled"
	}
	if entry.task.FinishedAt == "" {
		entry.task.FinishedAt = now
	}
	entry.task.UpdatedAt = now
	entry.task.SpeedBytesPerSec = 0
	entry.task.ArtifactAvailable = false
	resetEntryCheckpointLocked(entry)
	if spec.direction == TransferDirectionUpload {
		entry.task.CanRetry = entry.stagedPath != ""
		shouldAbortRemote = cli != nil && (uploadStarted || entry.hasRemoteUpload) && spec.uploadID != ""
		entry.hasRemoteUpload = false
		entry.uploadID = ""
		return nil, shouldAbortRemote
	}
	entry.task.CanRetry = true
	if entry.partPath != "" {
		removeFiles = append(removeFiles, entry.partPath)
	}
	if spec.destination == TransferDestBrowser && entry.stagedPath != "" {
		removeFiles = append(removeFiles, entry.stagedPath)
	}
	return removeFiles, false
}

func (m *Manager) applyFailedEntryLocked(entry *transferEntry, spec entryRunSpec, now string, runErr error, cli *fsmanager.Client, uploadStarted bool) (removeFiles []string, shouldAbortRemote bool) {
	entry.task.Status = TransferStatusFailed
	entry.task.ErrorCode = m.host.ErrorCodeOf(runErr)
	entry.task.ErrorMessage = runErr.Error()
	entry.task.FinishedAt = now
	entry.task.UpdatedAt = now
	entry.task.SpeedBytesPerSec = 0
	entry.task.ArtifactAvailable = false
	keepCheckpoint := entry.resumeOffset > 0 && fsmanager.IsResumableTransferError(runErr)
	if spec.direction == TransferDirectionUpload {
		entry.task.CanRetry = entry.stagedPath != ""
		if keepCheckpoint && entry.stagedPath != "" && spec.uploadID != "" {
			entry.hasRemoteUpload = true
			entry.task.Resumable = true
			entry.task.ResumeOffset = entry.resumeOffset
			if entry.task.PersistPartOnRestart {
				entry.task.PersistedUploadID = spec.uploadID
				entry.task.PersistedStagedPath = entry.stagedPath
				entry.task.PersistedResumeCompletedChunks = entry.resumeCompletedChunks
			}
			return nil, false
		}
		resetEntryCheckpointLocked(entry)
		shouldAbortRemote = cli != nil && (uploadStarted || entry.hasRemoteUpload) && spec.uploadID != ""
		entry.hasRemoteUpload = false
		entry.uploadID = ""
		return nil, shouldAbortRemote
	}
	entry.task.CanRetry = true
	if keepCheckpoint && entry.partPath != "" {
		entry.task.Resumable = true
		entry.task.ResumeOffset = entry.resumeOffset
		if entry.task.PersistPartOnRestart {
			entry.task.PersistedPartPath = entry.partPath
			entry.task.PersistedStagedPath = entry.stagedPath
			entry.task.PersistedResumeCompletedChunks = entry.resumeCompletedChunks
			entry.task.PersistedResumeFileSize = entry.resumeFileSize
			entry.task.PersistedResumeFileMtime = entry.resumeFileMtime
		}
		return nil, false
	}
	resetEntryCheckpointLocked(entry)
	if entry.partPath != "" {
		removeFiles = append(removeFiles, entry.partPath)
	}
	if spec.destination == TransferDestBrowser && entry.stagedPath != "" {
		removeFiles = append(removeFiles, entry.stagedPath)
	}
	return removeFiles, false
}

func applyInterruptedOnShutdownLocked(entry *transferEntry, spec entryRunSpec, now string) {
	entry.task.Status = TransferStatusFailed
	entry.task.ErrorCode = "interrupted"
	entry.task.ErrorMessage = "transfer interrupted by application shutdown"
	entry.task.FinishedAt = now
	entry.task.UpdatedAt = now
	entry.task.SpeedBytesPerSec = 0
	entry.task.ArtifactAvailable = false
	if spec.direction == TransferDirectionUpload {
		entry.task.CanRetry = entry.stagedPath != ""
		entry.task.PersistedStagedPath = entry.stagedPath
		if entry.resumeOffset > 0 && spec.uploadID != "" {
			entry.hasRemoteUpload = true
			entry.task.Resumable = true
			entry.task.ResumeOffset = entry.resumeOffset
			entry.task.PersistedUploadID = spec.uploadID
			entry.task.PersistedResumeCompletedChunks = entry.resumeCompletedChunks
		}
		return
	}
	entry.task.CanRetry = true
	if entry.resumeOffset > 0 && entry.partPath != "" {
		entry.task.Resumable = true
		entry.task.ResumeOffset = entry.resumeOffset
		entry.task.PersistedPartPath = entry.partPath
		entry.task.PersistedStagedPath = entry.stagedPath
		entry.task.PersistedResumeCompletedChunks = entry.resumeCompletedChunks
		entry.task.PersistedResumeFileSize = entry.resumeFileSize
		entry.task.PersistedResumeFileMtime = entry.resumeFileMtime
	}
}

func (m *Manager) runEntry(ctx context.Context, entry *transferEntry, doneCh chan struct{}) {
	spec := m.snapshotEntryRunSpec(entry)
	opts := spec.opts
	opts.UploadID = spec.uploadID
	opts.Overwrite = &spec.overwrite
	opts.DisableAutoAbort = true
	if opts.ChunkRetryBackoff <= 0 {
		opts.ChunkRetryBackoff = fsmanager.DefaultChunkRetryBackoff
	}
	if spec.direction == TransferDirectionUpload && (m.host.UploadPayloadSplitBytes(ctx, spec.siteID) > 0 || m.host.HasUploadURLPool(ctx, spec.siteID)) {
		opts.ForceUnary = true
	}
	opts.ResumeOffset = spec.resumeOffset
	opts.ResumeCompletedChunks = spec.resumeCompletedChunks
	opts.PartFilePath = spec.partPath
	opts.PreservePartOnError = true
	opts.PreservePartOnCancel = entry.task.PersistPartOnRestart
	opts.ExpectedFileSize = spec.resumeFileSize
	opts.ExpectedMtime = spec.resumeFileMtime
	opts.OnCheckpoint = m.makeCheckpointCallback(entry, spec.direction)
	opts.OnChunkEvent = m.makeChunkEventCallback(entry)

	execRes, runErr := m.executeEntryTransfer(ctx, spec, opts, m.makeProgressCallback(entry))
	site := execRes.site
	cli := execRes.cli
	cancelClient := execRes.cancelClient
	upResp := execRes.upResp
	dlResp := execRes.dlResp
	uploadStarted := execRes.uploadStarted
	if cancelClient != nil {
		defer cancelClient()
	}

	now := hostdeps.NowRFC3339()
	var removeFiles []string
	var abortTargets []remoteUploadAbortTarget
	var shouldAbortRemote bool

	m.mu.Lock()
	wasDeleted := entry.deleted
	wasCanceled := entry.task.Status == TransferStatusCanceled || errors.Is(runErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)
	if entry.cancel != nil {
		entry.cancel()
		entry.cancel = nil
	}
	entry.inFlight = false
	if m.runningBySite[spec.siteID] > 0 {
		m.runningBySite[spec.siteID]--
	}
	if spec.destination == TransferDestWorkspace && spec.targetLocalPath != "" && m.activeLocalPaths[spec.targetLocalPath] == spec.taskID {
		delete(m.activeLocalPaths, spec.targetLocalPath)
	}

	if wasDeleted {
		if spec.stagedPath != "" {
			removeFiles = append(removeFiles, spec.stagedPath)
		}
		if spec.partPath != "" {
			removeFiles = append(removeFiles, spec.partPath)
		}
		if spec.direction == TransferDirectionUpload && cli != nil && (uploadStarted || entry.hasRemoteUpload) && spec.uploadID != "" && (runErr != nil || wasCanceled) {
			shouldAbortRemote = true
		}
		m.dispatchSiteLocked(spec.siteID)
		m.mu.Unlock()
		for _, p := range removeFiles {
			_ = os.Remove(p)
		}
		close(doneCh)
		if shouldAbortRemote && !m.IsClosed() {
			abortCtx, abortCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = cli.AbortUploadWithOptionsContext(abortCtx, spec.uploadID, spec.remotePath, spec.opts, spec.allowedRoots)
			abortCancel()
		}
		return
	}

	switch {
	case runErr == nil && !wasCanceled:
		removeFiles = append(removeFiles, applyCompletedEntryLocked(entry, spec, now, upResp, dlResp)...)
	case m.closed && entry.task.PersistPartOnRestart:
		applyInterruptedOnShutdownLocked(entry, spec, now)
	case wasCanceled:
		var rm []string
		rm, shouldAbortRemote = applyCanceledEntryLocked(entry, spec, now, cli, uploadStarted)
		removeFiles = append(removeFiles, rm...)
	default:
		var rm []string
		rm, shouldAbortRemote = m.applyFailedEntryLocked(entry, spec, now, runErr, cli, uploadStarted)
		removeFiles = append(removeFiles, rm...)
	}

	finalTask, artifactPath := m.snapshotEntryNoStatLocked(entry)
	prunedFiles, prunedAborts := m.pruneFinishedForSiteLocked(spec.siteID)
	removeFiles = append(removeFiles, prunedFiles...)
	abortTargets = append(abortTargets, prunedAborts...)
	m.dispatchSiteLocked(spec.siteID)
	m.mu.Unlock()

	for _, p := range removeFiles {
		_ = os.Remove(p)
	}
	close(doneCh)
	hydrateArtifactAvailability(&finalTask, artifactPath)
	m.host.PersistFileTransferSnapshot(finalTask)

	if shouldAbortRemote && !m.IsClosed() {
		abortCtx, abortCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = cli.AbortUploadWithOptionsContext(abortCtx, spec.uploadID, spec.remotePath, spec.opts, spec.allowedRoots)
		abortCancel()
	}
	m.abortRemoteUploads(abortTargets)
	if m.IsClosed() {
		return
	}

	auditSiteID := spec.siteID
	if site != nil && site.ID != "" {
		auditSiteID = site.ID
	}
	m.logCompletionAudit(context.Background(), spec.actor, auditSiteID, finalTask, runErr, spec.allowedRoots)
}
