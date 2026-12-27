package transfers

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/store"
)

func (m *Manager) ListFileTransfers(ctx context.Context, siteID, directionFilter, statusFilter string) (*FileTransferListResponse, error) {
	if _, err := m.host.Store().GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	dirClean := strings.ToLower(strings.TrimSpace(directionFilter))
	if dirClean != "" && dirClean != string(TransferDirectionUpload) && dirClean != string(TransferDirectionDownload) {
		return nil, fmt.Errorf("%w: direction must be upload or download", hostdeps.ErrInvalidInput)
	}
	stClean := strings.ToLower(strings.TrimSpace(statusFilter))
	switch stClean {
	case "", "active", string(TransferStatusQueued), string(TransferStatusRunning), string(TransferStatusCompleted), string(TransferStatusFailed), string(TransferStatusCanceled):
	default:
		return nil, fmt.Errorf("%w: unsupported status filter %q", hostdeps.ErrInvalidInput, statusFilter)
	}

	out := &FileTransferListResponse{
		Transfers: make([]FileTransferTask, 0),
	}
	type pendingStat struct {
		idx          int
		artifactPath string
	}
	var toStat []pendingStat

	m.mu.Lock()
	for _, v := range slices.Backward(m.order) {
		entry := m.tasks[v]
		if entry == nil || entry.task.SiteID != siteID {
			continue
		}
		snap, artifactPath := m.snapshotEntryNoStatLocked(entry)
		out.Summary.Total++
		switch snap.Status {
		case TransferStatusQueued:
			out.Summary.Queued++
			out.Summary.Active++
		case TransferStatusRunning:
			out.Summary.Running++
			out.Summary.Active++
		case TransferStatusCompleted:
			out.Summary.Completed++
		case TransferStatusFailed:
			out.Summary.Failed++
		case TransferStatusCanceled:
			out.Summary.Canceled++
		}
		if dirClean != "" && string(snap.Direction) != dirClean {
			continue
		}
		if stClean == "active" {
			if snap.Status != TransferStatusQueued && snap.Status != TransferStatusRunning {
				continue
			}
		} else if stClean != "" && string(snap.Status) != stClean {
			continue
		}
		idx := len(out.Transfers)
		out.Transfers = append(out.Transfers, snap)
		if artifactPath != "" {
			toStat = append(toStat, pendingStat{idx: idx, artifactPath: artifactPath})
		}
	}
	m.mu.Unlock()

	for _, item := range toStat {
		hydrateArtifactAvailability(&out.Transfers[item.idx], item.artifactPath)
	}
	return out, nil
}

func (m *Manager) GetFileTransfer(ctx context.Context, siteID, taskID string) (*FileTransferTask, error) {
	if _, err := m.host.Store().GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	m.mu.Lock()
	entry := m.tasks[strings.TrimSpace(taskID)]
	if entry == nil || entry.task.SiteID != siteID {
		m.mu.Unlock()
		return nil, store.ErrNotFound
	}
	snap, artifactPath := m.snapshotEntryNoStatLocked(entry)
	m.mu.Unlock()
	hydrateArtifactAvailability(&snap, artifactPath)
	return &snap, nil
}

func waitWorkerStop(ctx context.Context, doneCh chan struct{}, maxWait time.Duration) bool {
	if doneCh == nil {
		return true
	}
	timer := time.NewTimer(maxWait)
	defer timer.Stop()
	select {
	case <-doneCh:
		return true
	case <-ctx.Done():
		return false
	case <-timer.C:
		return false
	}
}

func (m *Manager) CancelFileTransfer(ctx context.Context, actor hostdeps.Actor, siteID, taskID string) (*FileTransferTask, error) {
	if _, err := m.host.Store().GetSite(ctx, siteID); err != nil {
		m.host.LogActivityWithDetails(ctx, actor, "file.transfer.cancel", siteID, "", "deny", m.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary: "Cancel file transfer failed",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  m.host.ErrorResultDetails(err),
		})
		return nil, err
	}

	m.mu.Lock()
	entry := m.tasks[strings.TrimSpace(taskID)]
	if entry == nil || entry.task.SiteID != siteID {
		m.mu.Unlock()
		m.host.LogActivityWithDetails(ctx, actor, "file.transfer.cancel", siteID, "", "deny", "not_found", &store.ActivityDetails{
			Summary: "Cancel file transfer failed",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  m.host.ErrorResultDetails(store.ErrNotFound),
		})
		return nil, store.ErrNotFound
	}

	var cancelFn context.CancelFunc
	var removePaths []string
	var abortTargets []remoteUploadAbortTarget
	now := hostdeps.NowRFC3339()
	switch entry.task.Status {
	case TransferStatusQueued:
		entry.task.Status = TransferStatusCanceled
		entry.task.ErrorCode = "canceled"
		entry.task.ErrorMessage = "transfer canceled by user"
		entry.task.FinishedAt = now
		entry.task.UpdatedAt = now
		entry.task.SpeedBytesPerSec = 0
		entry.task.ArtifactAvailable = false
		entry.task.CanRetry = entry.task.Direction == TransferDirectionDownload || entry.stagedPath != ""
		resetEntryCheckpointLocked(entry)
		if entry.partPath != "" {
			removePaths = append(removePaths, entry.partPath)
		}
		if entry.task.Direction == TransferDirectionUpload && entry.hasRemoteUpload && entry.uploadID != "" {
			abortTargets = append(abortTargets, remoteUploadAbortTarget{
				siteID:       entry.task.SiteID,
				uploadID:     entry.uploadID,
				allowedRoots: append([]string(nil), entry.allowedRoots...),
			})
			entry.hasRemoteUpload = false
			entry.uploadID = ""
		}
	case TransferStatusRunning:
		entry.task.Status = TransferStatusCanceled
		entry.task.ErrorCode = "canceled"
		entry.task.ErrorMessage = "transfer canceled by user"
		entry.task.FinishedAt = now
		entry.task.UpdatedAt = now
		entry.task.SpeedBytesPerSec = 0
		entry.task.ArtifactAvailable = false
		entry.task.CanRetry = entry.task.Direction == TransferDirectionDownload || entry.stagedPath != ""
		resetEntryCheckpointLocked(entry)
		cancelFn = entry.cancel
	default:
		// Already terminal -> idempotent return
	}
	snap, artifactPath := m.snapshotEntryNoStatLocked(entry)
	m.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	for _, p := range removePaths {
		_ = os.Remove(p)
	}
	m.abortRemoteUploads(abortTargets)
	hydrateArtifactAvailability(&snap, artifactPath)
	m.host.PersistFileTransferSnapshot(snap)

	m.host.LogActivityWithDetails(ctx, actor, "file.transfer.cancel", siteID, hostdeps.SanitizePath(snap.RemotePath), "allow", "ok", &store.ActivityDetails{
		Summary:    "Canceled file transfer task",
		Params:     map[string]any{"transfer_id": snap.ID, "direction": string(snap.Direction)},
		TargetPath: hostdeps.SanitizePath(snap.RemotePath),
		Result:     map[string]any{"status": string(snap.Status)},
	})
	return &snap, nil
}

func (m *Manager) DeleteFileTransfer(ctx context.Context, siteID, taskID string) error {
	if _, err := m.host.Store().GetSite(ctx, siteID); err != nil {
		return err
	}
	cleanTaskID := strings.TrimSpace(taskID)
	m.mu.Lock()
	entry := m.tasks[cleanTaskID]
	if entry == nil || entry.task.SiteID != siteID {
		m.mu.Unlock()
		return store.ErrNotFound
	}
	if !IsTerminalTransferStatus(entry.task.Status) {
		m.mu.Unlock()
		return fmt.Errorf("%w: cancel active transfer before deleting", store.ErrConflict)
	}
	if entry.inFlight && entry.workerDone != nil {
		doneCh := entry.workerDone
		m.mu.Unlock()
		if !waitWorkerStop(ctx, doneCh, 2*time.Second) {
			return fmt.Errorf("%w: transfer is still stopping; try again shortly", store.ErrConflict)
		}
		m.mu.Lock()
		entry = m.tasks[cleanTaskID]
		if entry == nil || entry.task.SiteID != siteID {
			m.mu.Unlock()
			return store.ErrNotFound
		}
		if entry.inFlight || !IsTerminalTransferStatus(entry.task.Status) {
			m.mu.Unlock()
			return fmt.Errorf("%w: cancel active transfer before deleting", store.ErrConflict)
		}
	}
	entry.deleted = true
	var removePaths []string
	var abortTargets []remoteUploadAbortTarget
	if entry.stagedPath != "" {
		removePaths = append(removePaths, entry.stagedPath)
	}
	if entry.partPath != "" {
		removePaths = append(removePaths, entry.partPath)
	}
	if entry.task.Direction == TransferDirectionUpload && entry.hasRemoteUpload && entry.uploadID != "" {
		abortTargets = append(abortTargets, remoteUploadAbortTarget{
			siteID:       entry.task.SiteID,
			uploadID:     entry.uploadID,
			allowedRoots: append([]string(nil), entry.allowedRoots...),
		})
	}
	delete(m.tasks, entry.task.ID)
	kept := make([]string, 0, len(m.order))
	for _, id := range m.order {
		if id != entry.task.ID {
			kept = append(kept, id)
		}
	}
	m.order = kept
	m.mu.Unlock()

	for _, p := range removePaths {
		_ = os.Remove(p)
	}
	m.abortRemoteUploads(abortTargets)
	if err := m.host.Store().DeleteFileTransfer(ctx, siteID, entry.task.ID); err != nil {
		log.Printf("DeleteFileTransfer: remove persisted task %s: %v", entry.task.ID, err)
	}
	return nil
}

func (m *Manager) ClearFinishedFileTransfers(ctx context.Context, siteID string) (int, error) {
	if _, err := m.host.Store().GetSite(ctx, siteID); err != nil {
		return 0, err
	}
	m.mu.Lock()
	var removePaths []string
	var removedIDs []string
	var abortTargets []remoteUploadAbortTarget
	kept := make([]string, 0, len(m.order))
	removed := 0
	for _, id := range m.order {
		entry := m.tasks[id]
		if entry == nil {
			continue
		}
		if entry.task.SiteID == siteID && IsTerminalTransferStatus(entry.task.Status) {
			entry.deleted = true
			if !entry.inFlight {
				if entry.stagedPath != "" {
					removePaths = append(removePaths, entry.stagedPath)
				}
				if entry.partPath != "" {
					removePaths = append(removePaths, entry.partPath)
				}
				if entry.task.Direction == TransferDirectionUpload && entry.hasRemoteUpload && entry.uploadID != "" {
					abortTargets = append(abortTargets, remoteUploadAbortTarget{
						siteID:       entry.task.SiteID,
						uploadID:     entry.uploadID,
						allowedRoots: append([]string(nil), entry.allowedRoots...),
					})
				}
			}
			delete(m.tasks, id)
			removedIDs = append(removedIDs, id)
			removed++
			continue
		}
		kept = append(kept, id)
	}
	m.order = kept
	m.mu.Unlock()

	for _, p := range removePaths {
		_ = os.Remove(p)
	}
	m.abortRemoteUploads(abortTargets)
	if len(removedIDs) > 0 {
		if err := m.host.Store().DeleteFileTransfersByIDs(ctx, siteID, removedIDs); err != nil {
			log.Printf("ClearFinishedFileTransfers: remove persisted tasks for site %s: %v", siteID, err)
		}
	}
	return removed, nil
}

func (m *Manager) GetFileTransferArtifact(ctx context.Context, siteID, taskID string) (*TransferArtifact, error) {
	if _, err := m.host.Store().GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	m.mu.Lock()
	entry := m.tasks[strings.TrimSpace(taskID)]
	if entry == nil || entry.task.SiteID != siteID {
		m.mu.Unlock()
		return nil, store.ErrNotFound
	}
	if entry.task.Direction != TransferDirectionDownload || entry.task.Status != TransferStatusCompleted {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: transfer artifact is only available for completed downloads", store.ErrConflict)
	}
	artifactPath := entry.targetLocalPath
	if entry.task.Destination == TransferDestBrowser {
		artifactPath = entry.stagedPath
	}
	fileName := entry.task.FileName
	if entry.task.SaveAs != "" {
		fileName = filepath.Base(entry.task.SaveAs)
	}
	algo := entry.task.ChecksumAlgorithm
	checksum := entry.task.Checksum
	sha := entry.task.SHA256
	md5Hex := entry.task.MD5
	m.mu.Unlock()

	if artifactPath == "" {
		return nil, store.ErrNotFound
	}
	st, err := os.Stat(artifactPath)
	if err != nil || st.IsDir() {
		return nil, store.ErrNotFound
	}
	return &TransferArtifact{
		Path:              artifactPath,
		FileName:          fileName,
		SizeBytes:         st.Size(),
		ChecksumAlgorithm: algo,
		Checksum:          checksum,
		SHA256:            sha,
		MD5:               md5Hex,
	}, nil
}
