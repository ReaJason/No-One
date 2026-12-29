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

	mu                  sync.Mutex
	closed              bool
	tasks               map[string]*transferEntry
	order               []string
	runningBySite       map[string]int
	maxConcurrentBySite map[string]int
	activeLocalPaths    map[string]string
	closeCtx            context.Context
	closeCancel         context.CancelFunc
	wg                  sync.WaitGroup
}

func NewManager(host Host, workspaceDir string) *Manager {
	stageDir := filepath.Join(workspaceDir, ".staging", "transfers")
	closeCtx, closeCancel := context.WithCancel(context.Background())
	m := &Manager{
		host:                 host,
		stagingDir:           stageDir,
		maxConcurrentPerSite: defaultMaxConcurrentTransfersPerSite,
		maxFinishedPerSite:   defaultMaxFinishedTransfersPerSite,
		tasks:                make(map[string]*transferEntry),
		runningBySite:        make(map[string]int),
		maxConcurrentBySite:  make(map[string]int),
		activeLocalPaths:     make(map[string]string),
		closeCtx:             closeCtx,
		closeCancel:          closeCancel,
	}
	preserved := m.restorePersistedTransfers()
	sweepUnreferencedStagingFiles(stageDir, preserved)
	return m
}

func (m *Manager) SetSiteMaxConcurrency(siteID string, limit int) {
	cleanSiteID := strings.TrimSpace(siteID)
	if cleanSiteID == "" {
		return
	}
	m.mu.Lock()
	if limit >= 1 && limit <= 8 {
		m.maxConcurrentBySite[cleanSiteID] = limit
	} else {
		delete(m.maxConcurrentBySite, cleanSiteID)
	}
	m.dispatchSiteLocked(cleanSiteID)
	m.mu.Unlock()
}

func (m *Manager) siteMaxConcurrencyLocked(siteID string) int {
	if limit, ok := m.maxConcurrentBySite[siteID]; ok && limit >= 1 && limit <= 8 {
		return limit
	}
	return m.maxConcurrentPerSite
}

func isRegularNonEmptyFile(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() || fi.Size() <= 0 {
		return false
	}
	return true
}

func isRegularFile(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() {
		return false
	}
	return true
}

func sweepUnreferencedStagingFiles(stageDir string, preserved map[string]struct{}) {
	if len(preserved) == 0 {
		_ = os.RemoveAll(stageDir)
		return
	}
	entries, err := os.ReadDir(stageDir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		fullPath := filepath.Clean(filepath.Join(stageDir, ent.Name()))
		if _, keep := preserved[fullPath]; keep {
			continue
		}
		_ = os.RemoveAll(fullPath)
	}
}

func (m *Manager) restorePersistedTransfers() map[string]struct{} {
	preserved := make(map[string]struct{})
	if m.host == nil || m.host.Store() == nil {
		return preserved
	}
	records, err := m.host.Store().ListAllFileTransfers(context.Background())
	if err != nil {
		log.Printf("restorePersistedTransfers: load transfers from sqlite: %v", err)
		return preserved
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
		entry := &transferEntry{
			task:            task,
			resumeFileSize:  -1,
			resumeFileMtime: -1,
		}
		if task.Direction == TransferDirectionDownload && task.Destination == TransferDestWorkspace {
			entry.targetLocalPath = task.LocalPath
		}
		keptCheckpoint := restoreEntryCheckpoint(entry, preserved)
		needsPersist := normalizeRestoredTask(&entry.task, now, keptCheckpoint)
		if entry.task.Destination == TransferDestBrowser && !keptCheckpoint {
			entry.task.ArtifactAvailable = false
		}
		m.tasks[entry.task.ID] = entry
		m.order = append(m.order, entry.task.ID)
		if needsPersist {
			m.host.PersistFileTransferSnapshot(entry.task)
		}
	}
	return preserved
}

func restoreEntryCheckpoint(entry *transferEntry, preserved map[string]struct{}) bool {
	task := &entry.task
	if !task.PersistPartOnRestart {
		clearPersistedCheckpointFields(task)
		return false
	}
	if task.Direction == TransferDirectionUpload {
		if !isRegularFile(task.PersistedStagedPath) {
			clearPersistedCheckpointFields(task)
			return false
		}
		entry.stagedPath = task.PersistedStagedPath
		preserved[filepath.Clean(task.PersistedStagedPath)] = struct{}{}
		task.CanRetry = true
		if task.ResumeOffset > 0 && strings.TrimSpace(task.PersistedUploadID) != "" {
			entry.uploadID = task.PersistedUploadID
			entry.hasRemoteUpload = true
			entry.resumeOffset = task.ResumeOffset
			entry.resumeCompletedChunks = task.PersistedResumeCompletedChunks
			task.Resumable = true
			return true
		}
		task.Resumable = false
		task.ResumeOffset = 0
		return true
	}
	if task.Direction == TransferDirectionDownload && task.ResumeOffset > 0 && isRegularNonEmptyFile(task.PersistedPartPath) {
		entry.partPath = task.PersistedPartPath
		preserved[filepath.Clean(task.PersistedPartPath)] = struct{}{}
		if task.Destination == TransferDestBrowser && task.PersistedStagedPath != "" {
			entry.stagedPath = task.PersistedStagedPath
			preserved[filepath.Clean(task.PersistedStagedPath)] = struct{}{}
		}
		entry.resumeOffset = task.ResumeOffset
		entry.resumeCompletedChunks = task.PersistedResumeCompletedChunks
		if task.PersistedResumeFileSize > 0 {
			entry.resumeFileSize = task.PersistedResumeFileSize
		}
		if task.PersistedResumeFileMtime > 0 {
			entry.resumeFileMtime = task.PersistedResumeFileMtime
		}
		task.Resumable = true
		task.CanRetry = true
		return true
	}
	clearPersistedCheckpointFields(task)
	return false
}

func normalizeRestoredTask(task *FileTransferTask, now string, keptCheckpoint bool) bool {
	if !IsTerminalTransferStatus(task.Status) {
		task.Status = TransferStatusFailed
		task.ErrorCode = "interrupted"
		task.ErrorMessage = "transfer interrupted by application restart"
		task.FinishedAt = now
		task.UpdatedAt = now
		task.SpeedBytesPerSec = 0
		if !keptCheckpoint {
			task.Resumable = false
			task.ResumeOffset = 0
			task.CanRetry = task.Direction == TransferDirectionDownload
		}
		return true
	}
	if !keptCheckpoint {
		task.Resumable = false
		task.ResumeOffset = 0
		if task.Direction == TransferDirectionUpload {
			task.CanRetry = false
		}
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
	if len(targets) == 0 {
		return
	}
	for _, target := range targets {
		if strings.TrimSpace(target.uploadID) == "" || strings.TrimSpace(target.siteID) == "" {
			continue
		}
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return
		}
		m.wg.Add(1)
		baseCtx := m.closeCtx
		m.mu.Unlock()
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		go func(t remoteUploadAbortTarget, parentCtx context.Context) {
			defer m.wg.Done()
			abortCtx, abortCancel := context.WithTimeout(parentCtx, 2*time.Second)
			defer abortCancel()
			_, cli, cancelClient, err := m.host.NewFSClient(abortCtx, t.siteID)
			if err != nil {
				return
			}
			defer cancelClient()
			_ = cli.AbortUploadWithOptionsContext(abortCtx, t.uploadID, t.remotePath, fsmanager.TransferOptions{
				RemoteStagingMode: t.stagingMode,
				RemoteTempDir:     t.remoteTempDir,
			}, t.allowedRoots)
		}(target, baseCtx)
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
	var persistSnaps []FileTransferTask
	for _, entry := range m.tasks {
		if entry.cancel != nil {
			cancels = append(cancels, entry.cancel)
		}
		if entry.task.Status == TransferStatusQueued {
			if entry.task.PersistPartOnRestart {
				entry.task.Status = TransferStatusFailed
				entry.task.ErrorCode = "interrupted"
				entry.task.ErrorMessage = "transfer interrupted by application shutdown"
				entry.task.FinishedAt = now
				entry.task.UpdatedAt = now
				entry.task.SpeedBytesPerSec = 0
				if entry.task.Direction == TransferDirectionUpload {
					entry.task.CanRetry = entry.stagedPath != ""
					entry.task.PersistedStagedPath = entry.stagedPath
					if entry.resumeOffset > 0 && entry.uploadID != "" {
						entry.task.Resumable = true
						entry.task.ResumeOffset = entry.resumeOffset
						entry.task.PersistedUploadID = entry.uploadID
						entry.task.PersistedResumeCompletedChunks = entry.resumeCompletedChunks
					}
				} else {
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
				snap, _ := m.snapshotEntryNoStatLocked(entry)
				persistSnaps = append(persistSnaps, snap)
			} else {
				entry.task.Status = TransferStatusCanceled
				entry.task.ErrorCode = "canceled"
				entry.task.ErrorMessage = "transfer canceled during shutdown"
				entry.task.FinishedAt = now
				entry.task.UpdatedAt = now
				entry.task.CanRetry = false
				resetEntryCheckpointLocked(entry)
			}
		}
	}
	m.mu.Unlock()

	if m.closeCancel != nil {
		m.closeCancel()
	}
	for _, fn := range cancels {
		fn()
	}
	m.wg.Wait()

	preserved := make(map[string]struct{})
	var removePaths []string
	m.mu.Lock()
	for _, entry := range m.tasks {
		if entry.task.PersistPartOnRestart && (entry.task.Resumable || (entry.task.ErrorCode == "interrupted" && entry.stagedPath != "")) {
			if entry.partPath != "" && isRegularNonEmptyFile(entry.partPath) {
				preserved[filepath.Clean(entry.partPath)] = struct{}{}
			}
			if entry.stagedPath != "" && isRegularFile(entry.stagedPath) {
				preserved[filepath.Clean(entry.stagedPath)] = struct{}{}
			}
			continue
		}
		if entry.partPath != "" {
			removePaths = append(removePaths, entry.partPath)
		}
	}
	m.mu.Unlock()

	for _, snap := range persistSnaps {
		m.host.PersistFileTransferSnapshot(snap)
	}
	for _, p := range removePaths {
		if _, keep := preserved[filepath.Clean(p)]; !keep {
			_ = os.Remove(p)
		}
	}
	sweepUnreferencedStagingFiles(m.stagingDir, preserved)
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
				abortTargets = append(abortTargets, makeAbortTargetFromEntry(entry))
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
	if len(t.ChunkEvents) > 0 {
		t.ChunkEvents = append([]fsmanager.TransferChunkEvent(nil), t.ChunkEvents...)
	}
	t.RetryBackoffJitter = cloneBoolPtr(t.RetryBackoffJitter)
	t.AdaptiveChunkDowngrade = cloneBoolPtr(t.AdaptiveChunkDowngrade)
	t.PinUploadEndpoint = cloneBoolPtr(t.PinUploadEndpoint)
	t.NodeAffinityRetries = cloneIntPtr(t.NodeAffinityRetries)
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
	next.task.NodeAffinityMismatches = 0
	next.task.ChunkEvents = nil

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
		next.task.TotalChunks = calcTransferEstimatedChunks(next.task.TotalBytes, next.task.ChunkSize, next.task.RandomChunkSize, next.task.MinChunkSize, next.task.MaxChunkSize)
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
	for m.runningBySite[siteID] < m.siteMaxConcurrencyLocked(siteID) {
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
				abortTargets = append(abortTargets, makeAbortTargetFromEntry(e))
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
