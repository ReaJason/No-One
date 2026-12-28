package transfers

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/fsmanager"
)

// Manager owns queued and active async file transfer tasks and their worker goroutines.
type Manager struct {
	host                 Host
	stagingDir           string
	maxConcurrentPerSite int
	maxFinishedPerSite   int

	mu               sync.Mutex
	closed           bool
	tasks            map[string]*transferEntry
	order            []string
	runningBySite    map[string]int
	activeLocalPaths map[string]string
	wg               sync.WaitGroup
}

func NewManager(host Host, workspaceDir string) *Manager {
	stageDir := filepath.Join(workspaceDir, ".staging", "transfers")
	_ = os.RemoveAll(stageDir)
	m := &Manager{
		host:                 host,
		stagingDir:           stageDir,
		maxConcurrentPerSite: defaultMaxConcurrentTransfersPerSite,
		maxFinishedPerSite:   defaultMaxFinishedTransfersPerSite,
		tasks:                make(map[string]*transferEntry),
		runningBySite:        make(map[string]int),
		activeLocalPaths:     make(map[string]string),
	}
	m.restorePersistedTransfers()
	return m
}

func (m *Manager) restorePersistedTransfers() {
	if m.host == nil || m.host.Store() == nil {
		return
	}
	records, err := m.host.Store().ListAllFileTransfers(context.Background())
	if err != nil {
		log.Printf("restorePersistedTransfers: load transfers from sqlite: %v", err)
		return
	}
	now := hostdeps.NowRFC3339()
	for _, rec := range records {
		var task FileTransferTask
		if err := json.Unmarshal(rec.Task, &task); err != nil {
			continue
		}
		if task.ID == "" || task.SiteID == "" {
			continue
		}
		needsPersist := normalizeRestoredTask(&task, now)
		targetLocalPath := ""
		if task.Direction == TransferDirectionDownload && task.Destination == TransferDestWorkspace {
			targetLocalPath = task.LocalPath
		}
		if task.Destination == TransferDestBrowser {
			// Browser transfer staging directory is recreated fresh on startup.
			task.ArtifactAvailable = false
		}
		m.tasks[task.ID] = &transferEntry{
			task:            task,
			targetLocalPath: targetLocalPath,
			resumeFileSize:  -1,
			resumeFileMtime: -1,
		}
		m.order = append(m.order, task.ID)
		if needsPersist {
			m.host.PersistFileTransferSnapshot(task)
		}
	}
}

func normalizeRestoredTask(task *FileTransferTask, now string) bool {
	if !IsTerminalTransferStatus(task.Status) {
		task.Status = TransferStatusFailed
		task.ErrorCode = "interrupted"
		task.ErrorMessage = "transfer interrupted by application restart"
		task.FinishedAt = now
		task.UpdatedAt = now
		task.SpeedBytesPerSec = 0
		task.Resumable = false
		task.ResumeOffset = 0
		task.CanRetry = task.Direction == TransferDirectionDownload
		return true
	}
	task.Resumable = false
	task.ResumeOffset = 0
	if task.Direction == TransferDirectionUpload {
		task.CanRetry = false
	}
	return false
}

func (m *Manager) EnsureStagingDir() (string, error) {
	if err := os.MkdirAll(m.stagingDir, 0o700); err != nil {
		return "", err
	}
	return m.stagingDir, nil
}

func (m *Manager) IsClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

func (m *Manager) abortRemoteUploads(targets []remoteUploadAbortTarget) {
	if len(targets) == 0 || m.IsClosed() {
		return
	}
	for _, target := range targets {
		if strings.TrimSpace(target.uploadID) == "" || strings.TrimSpace(target.siteID) == "" {
			continue
		}
		go func(t remoteUploadAbortTarget) {
			abortCtx, abortCancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer abortCancel()
			_, cli, cancelClient, err := m.host.NewFSClient(abortCtx, t.siteID)
			if err != nil {
				return
			}
			defer cancelClient()
			_ = cli.AbortUploadContext(abortCtx, t.uploadID, t.allowedRoots)
		}(target)
	}
}

func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	now := hostdeps.NowRFC3339()
	var cancels []context.CancelFunc
	var removePaths []string
	for _, entry := range m.tasks {
		if entry.cancel != nil {
			cancels = append(cancels, entry.cancel)
		}
		if entry.partPath != "" {
			removePaths = append(removePaths, entry.partPath)
		}
		if entry.task.Status == TransferStatusQueued {
			entry.task.Status = TransferStatusCanceled
			entry.task.ErrorCode = "canceled"
			entry.task.ErrorMessage = "transfer canceled during shutdown"
			entry.task.FinishedAt = now
			entry.task.UpdatedAt = now
			entry.task.CanRetry = false
			resetEntryCheckpointLocked(entry)
		}
	}
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	m.wg.Wait()
	for _, p := range removePaths {
		_ = os.Remove(p)
	}
	_ = os.RemoveAll(m.stagingDir)
}

func (m *Manager) CancelSite(siteID, reason string) {
	m.mu.Lock()
	now := hostdeps.NowRFC3339()
	var cancels []context.CancelFunc
	var removePaths []string
	var abortTargets []remoteUploadAbortTarget
	for _, entry := range m.tasks {
		if entry == nil || entry.task.SiteID != siteID {
			continue
		}
		if entry.task.Status != TransferStatusQueued && entry.task.Status != TransferStatusRunning {
			continue
		}
		entry.task.Status = TransferStatusCanceled
		entry.task.ErrorCode = "canceled"
		entry.task.ErrorMessage = reason
		entry.task.FinishedAt = now
		entry.task.UpdatedAt = now
		entry.task.SpeedBytesPerSec = 0
		entry.task.ArtifactAvailable = false
		entry.task.CanRetry = false
		resetEntryCheckpointLocked(entry)
		if !entry.inFlight {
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
		}
		if entry.cancel != nil {
			cancels = append(cancels, entry.cancel)
		}
	}
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	for _, p := range removePaths {
		_ = os.Remove(p)
	}
	m.abortRemoteUploads(abortTargets)
}

func (m *Manager) PruneSite(siteID string) {
	m.mu.Lock()
	var cancels []context.CancelFunc
	var doneChs []chan struct{}
	var removePaths []string
	keptOrder := make([]string, 0, len(m.order))
	for _, id := range m.order {
		entry := m.tasks[id]
		if entry == nil {
			continue
		}
		if entry.task.SiteID != siteID {
			keptOrder = append(keptOrder, id)
			continue
		}
		entry.deleted = true
		if entry.cancel != nil {
			cancels = append(cancels, entry.cancel)
		}
		if entry.inFlight && entry.workerDone != nil {
			doneChs = append(doneChs, entry.workerDone)
		}
		if entry.stagedPath != "" {
			removePaths = append(removePaths, entry.stagedPath)
		}
		if entry.partPath != "" {
			removePaths = append(removePaths, entry.partPath)
		}
		if entry.targetLocalPath != "" && m.activeLocalPaths[entry.targetLocalPath] == entry.task.ID {
			delete(m.activeLocalPaths, entry.targetLocalPath)
		}
		delete(m.tasks, id)
	}
	m.order = keptOrder
	delete(m.runningBySite, siteID)
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	for _, ch := range doneChs {
		<-ch
	}
	for _, p := range removePaths {
		_ = os.Remove(p)
	}
}

func (m *Manager) snapshotEntryNoStatLocked(entry *transferEntry) (FileTransferTask, string) {
	t := entry.task
	t.VerifyChecksum = t.ChecksumAlgorithm != fsmanager.ChecksumNone
	var artifactPath string
	if t.Direction == TransferDirectionDownload && t.Status == TransferStatusCompleted {
		artifactPath = entry.targetLocalPath
		if t.Destination == TransferDestBrowser {
			artifactPath = entry.stagedPath
		}
	}
	return t, artifactPath
}

func (m *Manager) findNextDispatchCandidateLocked(siteID string) *transferEntry {
	for _, id := range m.order {
		candidate := m.tasks[id]
		if candidate == nil || candidate.deleted || candidate.inFlight {
			continue
		}
		if candidate.task.SiteID != siteID || candidate.task.Status != TransferStatusQueued {
			continue
		}
		if candidate.task.Direction == TransferDirectionDownload &&
			candidate.task.Destination == TransferDestWorkspace &&
			candidate.targetLocalPath != "" &&
			m.activeLocalPaths[candidate.targetLocalPath] != "" {
			continue
		}
		return candidate
	}
	return nil
}

func (m *Manager) initEntryForDispatchLocked(next *transferEntry, cancel context.CancelFunc, doneCh chan struct{}, now string) {
	next.cancel = cancel
	next.inFlight = true
	next.workerDone = doneCh
	next.startedMono = time.Now()
	next.task.Status = TransferStatusRunning
	next.task.StartedAt = now
	next.task.UpdatedAt = now
	next.task.FinishedAt = ""
	next.task.ErrorCode = ""
	next.task.ErrorMessage = ""
	next.task.SpeedBytesPerSec = 0
	next.task.Checksum = ""
	next.task.SHA256 = ""
	next.task.MD5 = ""
	next.task.ChecksumVerified = false
	next.task.ArtifactAvailable = false
	next.task.CanRetry = false
	next.task.Resumable = false
	next.task.RetryCount = 0

	if next.resumeOffset > 0 {
		m.initResumedDispatchLocked(next)
		return
	}
	next.resumedBaseBytes = 0
	next.task.TransferredBytes = 0
	next.task.CompletedChunks = 0
	next.task.ResumeOffset = 0
	if next.task.Direction == TransferDirectionUpload {
		next.uploadID = newTransferUploadID()
		next.hasRemoteUpload = false
		next.task.TotalChunks = calcTransferTotalChunks(next.task.TotalBytes, next.task.ChunkSize)
		return
	}
	next.uploadID = ""
	next.hasRemoteUpload = false
	next.task.TotalBytes = 0
	next.task.TotalChunks = 0
	if next.task.Destination == TransferDestWorkspace && next.targetLocalPath != "" {
		m.activeLocalPaths[next.targetLocalPath] = next.task.ID
	}
}

func (m *Manager) initResumedDispatchLocked(next *transferEntry) {
	next.resumedBaseBytes = next.resumeOffset
	next.task.TransferredBytes = next.resumeOffset
	next.task.CompletedChunks = next.resumeCompletedChunks
	next.task.ResumeOffset = next.resumeOffset
	if next.task.Direction == TransferDirectionUpload {
		if next.uploadID == "" {
			next.uploadID = newTransferUploadID()
		}
		rem := max(next.task.TotalBytes-next.resumeOffset, 0)
		if rem == 0 {
			next.task.TotalChunks = max(next.resumeCompletedChunks, 1)
		} else {
			next.task.TotalChunks = next.resumeCompletedChunks + calcTransferTotalChunks(rem, next.task.ChunkSize)
		}
		return
	}
	if next.resumeFileSize > 0 {
		next.task.TotalBytes = next.resumeFileSize
		rem := max(next.resumeFileSize-next.resumeOffset, 0)
		if rem == 0 {
			next.task.TotalChunks = max(next.resumeCompletedChunks, 1)
		} else {
			next.task.TotalChunks = next.resumeCompletedChunks + calcTransferTotalChunks(rem, next.task.ChunkSize)
		}
	}
	if next.task.Destination == TransferDestWorkspace && next.targetLocalPath != "" {
		m.activeLocalPaths[next.targetLocalPath] = next.task.ID
	}
}

func (m *Manager) dispatchSiteLocked(siteID string) {
	if m.closed {
		return
	}
	for m.runningBySite[siteID] < m.maxConcurrentPerSite {
		next := m.findNextDispatchCandidateLocked(siteID)
		if next == nil {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		doneCh := make(chan struct{})
		m.initEntryForDispatchLocked(next, cancel, doneCh, hostdeps.NowRFC3339())
		m.runningBySite[siteID]++
		m.wg.Go(func() {
			m.runEntry(ctx, next, doneCh)
		})
	}
}

func (m *Manager) pruneFinishedForSiteLocked(siteID string) ([]string, []remoteUploadAbortTarget) {
	var finishedIDs []string
	for _, id := range m.order {
		e := m.tasks[id]
		if e != nil && !e.inFlight && e.task.SiteID == siteID && IsTerminalTransferStatus(e.task.Status) {
			finishedIDs = append(finishedIDs, id)
		}
	}
	excess := len(finishedIDs) - m.maxFinishedPerSite
	if excess <= 0 {
		return nil, nil
	}
	toDrop := make(map[string]bool, excess)
	var removePaths []string
	var abortTargets []remoteUploadAbortTarget
	for i := range excess {
		id := finishedIDs[i]
		toDrop[id] = true
		if e := m.tasks[id]; e != nil {
			if e.stagedPath != "" {
				removePaths = append(removePaths, e.stagedPath)
			}
			if e.partPath != "" {
				removePaths = append(removePaths, e.partPath)
			}
			if e.task.Direction == TransferDirectionUpload && e.hasRemoteUpload && e.uploadID != "" {
				abortTargets = append(abortTargets, remoteUploadAbortTarget{
					siteID:       e.task.SiteID,
					uploadID:     e.uploadID,
					allowedRoots: append([]string(nil), e.allowedRoots...),
				})
			}
			delete(m.tasks, id)
		}
	}
	kept := make([]string, 0, len(m.order)-excess)
	for _, id := range m.order {
		if !toDrop[id] {
			kept = append(kept, id)
		}
	}
	m.order = kept
	return removePaths, abortTargets
}
