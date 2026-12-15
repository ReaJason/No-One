package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/traffic"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

type TransferDirection string

const (
	TransferDirectionUpload   TransferDirection = "upload"
	TransferDirectionDownload TransferDirection = "download"
)

type TransferDestination string

const (
	TransferDestRemote    TransferDestination = "remote"
	TransferDestWorkspace TransferDestination = "workspace"
	TransferDestBrowser   TransferDestination = "browser"
)

type TransferStatus string

const (
	TransferStatusQueued    TransferStatus = "queued"
	TransferStatusRunning   TransferStatus = "running"
	TransferStatusCompleted TransferStatus = "completed"
	TransferStatusFailed    TransferStatus = "failed"
	TransferStatusCanceled  TransferStatus = "canceled"
)

type FileTransferTask struct {
	ID                 string                      `json:"id"`
	SiteID             string                      `json:"site_id"`
	SiteName           string                      `json:"site_name,omitempty"`
	Direction          TransferDirection           `json:"direction"`
	Destination        TransferDestination         `json:"destination"`
	Status             TransferStatus              `json:"status"`
	FileName           string                      `json:"file_name"`
	RemotePath         string                      `json:"remote_path"`
	ResolvedRemotePath string                      `json:"resolved_remote_path,omitempty"`
	LocalPath          string                      `json:"local_path,omitempty"`
	SaveAs             string                      `json:"save_as,omitempty"`
	CreateParents      bool                        `json:"create_parents,omitempty"`
	Overwrite          bool                        `json:"overwrite,omitempty"`
	ChunkSize          int                         `json:"chunk_size"`
	ChecksumAlgorithm  fsmanager.ChecksumAlgorithm `json:"checksum_algorithm"`
	VerifyChecksum     bool                        `json:"verify_checksum"`
	Checksum           string                      `json:"checksum,omitempty"`
	SHA256             string                      `json:"sha256,omitempty"`
	MD5                string                      `json:"md5,omitempty"`
	ChecksumVerified   bool                        `json:"checksum_verified"`
	TotalBytes         int64                       `json:"total_bytes"`
	TransferredBytes   int64                       `json:"transferred_bytes"`
	TotalChunks        int                         `json:"total_chunks"`
	CompletedChunks    int                         `json:"completed_chunks"`
	SpeedBytesPerSec   int64                       `json:"speed_bytes_per_sec"`
	ErrorCode          string                      `json:"error_code,omitempty"`
	ErrorMessage       string                      `json:"error_message,omitempty"`
	ArtifactAvailable  bool                        `json:"artifact_available"`
	CanRetry           bool                        `json:"can_retry"`
	CreatedAt          string                      `json:"created_at"`
	StartedAt          string                      `json:"started_at,omitempty"`
	FinishedAt         string                      `json:"finished_at,omitempty"`
	UpdatedAt          string                      `json:"updated_at"`
}

type FileTransferSummary struct {
	Total     int `json:"total"`
	Active    int `json:"active"`
	Queued    int `json:"queued"`
	Running   int `json:"running"`
	Completed int `json:"completed"`
	Failed    int `json:"failed"`
	Canceled  int `json:"canceled"`
}

type FileTransferListResponse struct {
	Transfers []FileTransferTask  `json:"transfers"`
	Summary   FileTransferSummary `json:"summary"`
}

type StartUploadTransferInput struct {
	RemotePath        string
	FileName          string
	StagedFilePath    string
	TotalBytes        int64
	CreateParents     bool
	Overwrite         bool
	ChunkSize         int
	ChecksumAlgorithm fsmanager.ChecksumAlgorithm
	AllowedRoots      []string
}

type StartDownloadTransferInput struct {
	RemotePath        string
	Destination       TransferDestination
	SaveAs            string
	ChunkSize         int
	ChecksumAlgorithm fsmanager.ChecksumAlgorithm
	AllowedRoots      []string
}

type RetryTransferInput struct {
	ChunkSize         *int
	ChecksumAlgorithm *fsmanager.ChecksumAlgorithm
}

type TransferArtifact struct {
	Path              string
	FileName          string
	SizeBytes         int64
	ChecksumAlgorithm fsmanager.ChecksumAlgorithm
	Checksum          string
	SHA256            string
	MD5               string
}

const (
	defaultMaxConcurrentTransfersPerSite = 2
	defaultMaxFinishedTransfersPerSite   = 200
)

type transferEntry struct {
	task            FileTransferTask
	actor           Actor
	allowedRoots    []string
	stagedPath      string
	targetLocalPath string
	uploadID        string
	cancel          context.CancelFunc
	startedMono     time.Time
	inFlight        bool
	workerDone      chan struct{}
	deleted         bool
}

type transferManager struct {
	svc                  *Service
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

func newTransferManager(svc *Service, workspaceDir string) *transferManager {
	stageDir := filepath.Join(workspaceDir, ".staging", "transfers")
	_ = os.RemoveAll(stageDir)
	return &transferManager{
		svc:                  svc,
		stagingDir:           stageDir,
		maxConcurrentPerSite: defaultMaxConcurrentTransfersPerSite,
		maxFinishedPerSite:   defaultMaxFinishedTransfersPerSite,
		tasks:                make(map[string]*transferEntry),
		runningBySite:        make(map[string]int),
		activeLocalPaths:     make(map[string]string),
	}
}

func validateTransferCarrierForSite(site *store.Site, direction TransferDirection, chunkSize int) error {
	if site == nil || site.TrafficProfile == nil {
		return nil
	}
	tp := site.TrafficProfile.Normalized()
	var carrierType, encoding string
	if direction == TransferDirectionUpload {
		carrierType = tp.Request.Carrier.Type
		encoding = tp.Request.Encoding
	} else {
		carrierType = tp.Response.Carrier.Type
		encoding = tp.Response.Encoding
	}
	if carrierType != traffic.CarrierHeader && carrierType != traffic.CarrierCookie && carrierType != traffic.CarrierQuery {
		return nil
	}
	frameBytes := chunkSize + 160
	var encoded int
	switch encoding {
	case traffic.EncodingBase64, traffic.EncodingBase64URL:
		encoded = ((frameBytes + 2) / 3) * 4
	case traffic.EncodingHex:
		encoded = frameBytes * 2
	default:
		encoded = frameBytes
	}
	if encoded > traffic.MaxNonBodyCarrierBytes {
		return &carrier.TransportError{
			Code: carrier.TransportErrPayloadExceedsCarrierLimit,
			Message: fmt.Sprintf(
				"chunk_size=%d bytes exceeds %s %s carrier limit (%d encoded bytes > %d bytes); switch traffic profile to a body carrier or reduce chunk_size",
				chunkSize, string(direction), carrierType, encoded, traffic.MaxNonBodyCarrierBytes,
			),
		}
	}
	return nil
}

func (m *transferManager) ensureStagingDir() (string, error) {
	if err := os.MkdirAll(m.stagingDir, 0o700); err != nil {
		return "", err
	}
	return m.stagingDir, nil
}

func (m *transferManager) close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	now := nowRFC3339()
	var cancels []context.CancelFunc
	for _, entry := range m.tasks {
		if entry.cancel != nil {
			cancels = append(cancels, entry.cancel)
		}
		if entry.task.Status == TransferStatusQueued {
			entry.task.Status = TransferStatusCanceled
			entry.task.ErrorCode = "canceled"
			entry.task.ErrorMessage = "transfer canceled during shutdown"
			entry.task.FinishedAt = now
			entry.task.UpdatedAt = now
			entry.task.CanRetry = false
		}
	}
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	m.wg.Wait()
	_ = os.RemoveAll(m.stagingDir)
}

func (m *transferManager) cancelSite(siteID, reason string) {
	m.mu.Lock()
	now := nowRFC3339()
	var cancels []context.CancelFunc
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
		if entry.cancel != nil {
			cancels = append(cancels, entry.cancel)
		}
	}
	m.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
}

func (m *transferManager) pruneSite(siteID string) {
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

func isTerminalTransferStatus(st TransferStatus) bool {
	return st == TransferStatusCompleted || st == TransferStatusFailed || st == TransferStatusCanceled
}

func remoteBaseName(remotePath string) string {
	return fsmanager.RemoteBaseName(remotePath)
}

func newTransferUploadID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func calcTransferTotalChunks(totalBytes int64, chunkSize int) int {
	if chunkSize <= 0 {
		return 0
	}
	if totalBytes <= 0 {
		return 1
	}
	return int((totalBytes + int64(chunkSize) - 1) / int64(chunkSize))
}

func (m *transferManager) snapshotEntryNoStatLocked(entry *transferEntry) (FileTransferTask, string) {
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

func hydrateArtifactAvailability(task *FileTransferTask, artifactPath string) {
	if task.Direction != TransferDirectionDownload || task.Status != TransferStatusCompleted {
		return
	}
	if artifactPath == "" {
		task.ArtifactAvailable = false
		return
	}
	if st, err := os.Stat(artifactPath); err == nil && !st.IsDir() {
		task.ArtifactAvailable = true
	} else {
		task.ArtifactAvailable = false
	}
}

func (m *transferManager) dispatchSiteLocked(siteID string) {
	if m.closed {
		return
	}
	for m.runningBySite[siteID] < m.maxConcurrentPerSite {
		var next *transferEntry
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
			next = candidate
			break
		}
		if next == nil {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		doneCh := make(chan struct{})
		now := nowRFC3339()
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
		next.task.TransferredBytes = 0
		next.task.CompletedChunks = 0
		next.task.SpeedBytesPerSec = 0
		next.task.Checksum = ""
		next.task.SHA256 = ""
		next.task.MD5 = ""
		next.task.ChecksumVerified = false
		next.task.ArtifactAvailable = false
		next.task.CanRetry = false
		if next.task.Direction == TransferDirectionUpload {
			next.uploadID = newTransferUploadID()
			next.task.TotalChunks = calcTransferTotalChunks(next.task.TotalBytes, next.task.ChunkSize)
		} else {
			next.uploadID = ""
			next.task.TotalBytes = 0
			next.task.TotalChunks = 0
			if next.task.Destination == TransferDestWorkspace && next.targetLocalPath != "" {
				m.activeLocalPaths[next.targetLocalPath] = next.task.ID
			}
		}

		m.runningBySite[siteID]++
		m.wg.Add(1)
		go m.runEntry(ctx, next, doneCh)
	}
}

func (m *transferManager) pruneFinishedForSiteLocked(siteID string) []string {
	var finishedIDs []string
	for _, id := range m.order {
		e := m.tasks[id]
		if e != nil && !e.inFlight && e.task.SiteID == siteID && isTerminalTransferStatus(e.task.Status) {
			finishedIDs = append(finishedIDs, id)
		}
	}
	excess := len(finishedIDs) - m.maxFinishedPerSite
	if excess <= 0 {
		return nil
	}
	toDrop := make(map[string]bool, excess)
	var removePaths []string
	for i := 0; i < excess; i++ {
		id := finishedIDs[i]
		toDrop[id] = true
		if e := m.tasks[id]; e != nil {
			if e.stagedPath != "" {
				removePaths = append(removePaths, e.stagedPath)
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
	return removePaths
}

func (m *transferManager) runEntry(ctx context.Context, entry *transferEntry, doneCh chan struct{}) {
	defer m.wg.Done()

	m.mu.Lock()
	siteID := entry.task.SiteID
	taskID := entry.task.ID
	direction := entry.task.Direction
	destination := entry.task.Destination
	remotePath := entry.task.RemotePath
	createParents := entry.task.CreateParents
	overwrite := entry.task.Overwrite
	stagedPath := entry.stagedPath
	targetLocalPath := entry.targetLocalPath
	uploadID := entry.uploadID
	actor := entry.actor
	allowedRoots := append([]string(nil), entry.allowedRoots...)
	opts := fsmanager.TransferOptions{
		ChunkSize:         entry.task.ChunkSize,
		ChecksumAlgorithm: entry.task.ChecksumAlgorithm,
		UploadID:          uploadID,
		Overwrite:         &overwrite,
		DisableAutoAbort:  true,
	}
	m.mu.Unlock()

	onProgress := func(p fsmanager.TransferProgress) {
		now := nowRFC3339()
		m.mu.Lock()
		if !entry.deleted && entry.task.Status == TransferStatusRunning {
			entry.task.TransferredBytes = p.TransferredBytes
			if p.TotalBytes >= 0 {
				entry.task.TotalBytes = p.TotalBytes
			}
			entry.task.CompletedChunks = p.CompletedChunks
			entry.task.TotalChunks = p.TotalChunks
			elapsed := time.Since(entry.startedMono).Seconds()
			if elapsed > 0.05 && p.TransferredBytes > 0 {
				entry.task.SpeedBytesPerSec = int64(float64(p.TransferredBytes) / elapsed)
			}
			entry.task.UpdatedAt = now
		}
		m.mu.Unlock()
	}

	site, cli, cancelClient, clientErr := m.svc.newFSClient(ctx, siteID)
	var (
		upResp        *fsmanager.UploadResponse
		dlResp        *fsmanager.DownloadResponse
		runErr        error
		uploadStarted bool
	)
	if clientErr != nil {
		runErr = clientErr
	} else {
		defer cancelClient()
		if direction == TransferDirectionUpload {
			uploadStarted = true
			upResp, runErr = cli.UploadFileWithOptionsContext(ctx, remotePath, stagedPath, createParents, opts, allowedRoots, onProgress)
		} else {
			destPath := targetLocalPath
			if destination == TransferDestBrowser {
				destPath = stagedPath
			}
			dlResp, runErr = cli.DownloadToFileWithOptionsContext(ctx, remotePath, destPath, opts, allowedRoots, onProgress)
		}
	}

	now := nowRFC3339()
	var removeFiles []string
	var shouldAbortRemote bool
	var finalTask FileTransferTask
	var artifactPath string
	var wasDeleted bool

	m.mu.Lock()
	wasDeleted = entry.deleted
	wasCanceled := entry.task.Status == TransferStatusCanceled || errors.Is(runErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)
	if entry.cancel != nil {
		entry.cancel()
		entry.cancel = nil
	}
	entry.inFlight = false
	if m.runningBySite[siteID] > 0 {
		m.runningBySite[siteID]--
	}
	if destination == TransferDestWorkspace && targetLocalPath != "" && m.activeLocalPaths[targetLocalPath] == taskID {
		delete(m.activeLocalPaths, targetLocalPath)
	}

	if wasDeleted {
		if stagedPath != "" {
			removeFiles = append(removeFiles, stagedPath)
		}
		if direction == TransferDirectionUpload && cli != nil && uploadStarted && uploadID != "" && (runErr != nil || wasCanceled) {
			shouldAbortRemote = true
		}
		m.dispatchSiteLocked(siteID)
		m.mu.Unlock()

		for _, p := range removeFiles {
			_ = os.Remove(p)
		}
		close(doneCh)
		if shouldAbortRemote && !m.isClosed() {
			abortCtx, abortCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = cli.AbortUploadContext(abortCtx, uploadID, allowedRoots)
			abortCancel()
		}
		return
	}

	switch {
	case runErr == nil && !wasCanceled:
		entry.task.Status = TransferStatusCompleted
		entry.task.FinishedAt = now
		entry.task.UpdatedAt = now
		entry.task.ErrorCode = ""
		entry.task.ErrorMessage = ""
		elapsed := time.Since(entry.startedMono).Seconds()
		if direction == TransferDirectionUpload && upResp != nil {
			entry.task.ResolvedRemotePath = sanitizePath(upResp.ResolvedPath)
			entry.task.TotalBytes = upResp.ReceivedBytes
			entry.task.TransferredBytes = upResp.ReceivedBytes
			entry.task.CompletedChunks = upResp.Chunks
			entry.task.TotalChunks = upResp.Chunks
			entry.task.ChecksumAlgorithm = upResp.ChecksumAlgorithm
			entry.task.Checksum = upResp.Checksum
			entry.task.SHA256 = upResp.SHA256
			entry.task.MD5 = upResp.MD5
			entry.task.ChecksumVerified = upResp.ChecksumVerified
			entry.task.ArtifactAvailable = false
			entry.task.CanRetry = false
			if elapsed > 0.01 && upResp.ReceivedBytes > 0 {
				entry.task.SpeedBytesPerSec = int64(float64(upResp.ReceivedBytes) / elapsed)
			}
			if entry.stagedPath != "" {
				removeFiles = append(removeFiles, entry.stagedPath)
				entry.stagedPath = ""
			}
		} else if direction == TransferDirectionDownload && dlResp != nil {
			entry.task.ResolvedRemotePath = sanitizePath(dlResp.ResolvedPath)
			entry.task.TotalBytes = dlResp.FileSize
			entry.task.TransferredBytes = dlResp.FileSize
			entry.task.CompletedChunks = dlResp.Chunks
			entry.task.TotalChunks = dlResp.Chunks
			entry.task.ChecksumAlgorithm = dlResp.ChecksumAlgorithm
			entry.task.Checksum = dlResp.Checksum
			entry.task.SHA256 = dlResp.SHA256
			entry.task.MD5 = dlResp.MD5
			entry.task.ChecksumVerified = dlResp.ChecksumVerified
			entry.task.ArtifactAvailable = true
			entry.task.CanRetry = true
			if destination == TransferDestWorkspace {
				entry.task.LocalPath = dlResp.LocalPath
			}
			if elapsed > 0.01 && dlResp.FileSize > 0 {
				entry.task.SpeedBytesPerSec = int64(float64(dlResp.FileSize) / elapsed)
			}
		}
	case wasCanceled:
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
		if direction == TransferDirectionUpload {
			entry.task.CanRetry = entry.stagedPath != ""
			shouldAbortRemote = cli != nil && uploadStarted && uploadID != ""
		} else {
			entry.task.CanRetry = true
			if destination == TransferDestBrowser && entry.stagedPath != "" {
				removeFiles = append(removeFiles, entry.stagedPath)
			}
		}
	default:
		entry.task.Status = TransferStatusFailed
		entry.task.ErrorCode = errorCodeOf(runErr)
		entry.task.ErrorMessage = runErr.Error()
		entry.task.FinishedAt = now
		entry.task.UpdatedAt = now
		entry.task.SpeedBytesPerSec = 0
		entry.task.ArtifactAvailable = false
		if direction == TransferDirectionUpload {
			entry.task.CanRetry = entry.stagedPath != ""
			shouldAbortRemote = cli != nil && uploadStarted && uploadID != ""
		} else {
			entry.task.CanRetry = true
			if destination == TransferDestBrowser && entry.stagedPath != "" {
				removeFiles = append(removeFiles, entry.stagedPath)
			}
		}
	}

	finalTask, artifactPath = m.snapshotEntryNoStatLocked(entry)
	pruned := m.pruneFinishedForSiteLocked(siteID)
	removeFiles = append(removeFiles, pruned...)
	m.dispatchSiteLocked(siteID)
	m.mu.Unlock()

	for _, p := range removeFiles {
		_ = os.Remove(p)
	}
	close(doneCh)
	hydrateArtifactAvailability(&finalTask, artifactPath)

	if shouldAbortRemote && !m.isClosed() {
		abortCtx, abortCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = cli.AbortUploadContext(abortCtx, uploadID, allowedRoots)
		abortCancel()
	}

	if m.isClosed() {
		return
	}

	auditSiteID := siteID
	if site != nil && site.ID != "" {
		auditSiteID = site.ID
	}
	auditCtx := context.Background()
	m.logCompletionAudit(auditCtx, actor, auditSiteID, finalTask, runErr, allowedRoots)
}

func (m *transferManager) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

func (m *transferManager) logCompletionAudit(ctx context.Context, actor Actor, siteID string, task FileTransferTask, runErr error, allowedRoots []string) {
	reqPath := sanitizePath(task.RemotePath)
	params := map[string]any{
		"transfer_id":        task.ID,
		"requested_path":     reqPath,
		"chunk_size":         task.ChunkSize,
		"checksum_algorithm": string(task.ChecksumAlgorithm),
		"verify_checksum":    task.VerifyChecksum,
		"destination":        string(task.Destination),
		"async":              true,
	}
	if task.Direction == TransferDirectionUpload {
		authScope := m.svc.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, allowedRoots)
		params["create_parents"] = task.CreateParents
		params["overwrite"] = task.Overwrite
		if task.Status == TransferStatusCompleted {
			resolved := sanitizePath(task.ResolvedRemotePath)
			m.svc.logActivityWithDetails(ctx, actor, "file.upload", siteID, resolved, "allow", "ok", &store.ActivityDetails{
				Summary:    "Completed async file upload",
				Params:     params,
				TargetPath: resolved,
				AuthScope:  authScope,
				Result: map[string]any{
					"resolved_path":      resolved,
					"received_bytes":     task.TotalBytes,
					"chunks":             task.CompletedChunks,
					"checksum_algorithm": string(task.ChecksumAlgorithm),
					"checksum":           task.Checksum,
					"checksum_verified":  task.ChecksumVerified,
					"sha256":             task.SHA256,
					"md5":                task.MD5,
				},
				HighRisk: true,
			})
			return
		}
		decision := "allow"
		if runErr != nil {
			decision = decisionForFileErr(runErr)
		}
		m.svc.logActivityWithDetails(ctx, actor, "file.upload", siteID, reqPath, decision, task.ErrorCode, &store.ActivityDetails{
			Summary:    "Async file upload did not complete",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result: map[string]any{
				"status":        string(task.Status),
				"error_code":    task.ErrorCode,
				"error_message": task.ErrorMessage,
			},
			HighRisk: true,
		})
		return
	}

	authScope := m.svc.buildActivityAuthScope(ctx, actor, siteID, ScopeFileRead, allowedRoots)
	if task.Status == TransferStatusCompleted {
		resolved := sanitizePath(task.ResolvedRemotePath)
		m.svc.logActivityWithDetails(ctx, actor, "file.download", siteID, resolved, "allow", "ok", &store.ActivityDetails{
			Summary:    "Completed async file download",
			Params:     params,
			TargetPath: resolved,
			AuthScope:  authScope,
			Result: map[string]any{
				"resolved_path":      resolved,
				"file_size":          task.TotalBytes,
				"chunks":             task.CompletedChunks,
				"checksum_algorithm": string(task.ChecksumAlgorithm),
				"checksum":           task.Checksum,
				"checksum_verified":  task.ChecksumVerified,
				"sha256":             task.SHA256,
				"md5":                task.MD5,
			},
		})
		return
	}
	decision := "allow"
	if runErr != nil {
		decision = decisionForFileErr(runErr)
	}
	m.svc.logActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, decision, task.ErrorCode, &store.ActivityDetails{
		Summary:    "Async file download did not complete",
		Params:     params,
		TargetPath: reqPath,
		AuthScope:  authScope,
		Result: map[string]any{
			"status":        string(task.Status),
			"error_code":    task.ErrorCode,
			"error_message": task.ErrorMessage,
		},
	})
}

func (s *Service) TransferStagingDir() (string, error) {
	return s.transfers.ensureStagingDir()
}

func (s *Service) StartFileUploadTransfer(ctx context.Context, actor Actor, siteID string, in StartUploadTransferInput) (*FileTransferTask, error) {
	reqPath := sanitizePath(in.RemotePath)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, in.AllowedRoots)
	params := map[string]any{
		"requested_path":     reqPath,
		"file_name":          in.FileName,
		"size_bytes":         in.TotalBytes,
		"create_parents":     in.CreateParents,
		"overwrite":          in.Overwrite,
		"chunk_size":         in.ChunkSize,
		"checksum_algorithm": string(in.ChecksumAlgorithm),
		"verify_checksum":    in.ChecksumAlgorithm != fsmanager.ChecksumNone,
		"async":              true,
	}

	fail := func(err error, summary string) (*FileTransferTask, error) {
		if in.StagedFilePath != "" {
			_ = os.Remove(in.StagedFilePath)
		}
		s.logActivityWithDetails(ctx, actor, "file.upload", siteID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    summary,
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}

	if strings.TrimSpace(in.RemotePath) == "" {
		return fail(fmt.Errorf("%w: path is required", ErrInvalidInput), "Async file upload rejected")
	}
	if strings.TrimSpace(in.StagedFilePath) == "" {
		return fail(fmt.Errorf("%w: staged file is required", ErrInvalidInput), "Async file upload rejected")
	}
	if err := fsmanager.ValidateTransferOptions(fsmanager.TransferOptions{
		ChunkSize:         in.ChunkSize,
		ChecksumAlgorithm: in.ChecksumAlgorithm,
	}); err != nil {
		return fail(fmt.Errorf("%w: %s", ErrInvalidInput, err.Error()), "Async file upload rejected")
	}
	if err := fsmanager.CheckAllowedRoots(in.RemotePath, in.AllowedRoots); err != nil {
		return fail(err, "Async file upload denied")
	}
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return fail(err, "Async file upload denied or failed")
	}
	if site.ArchivedAt != nil {
		return fail(ErrSiteArchived, "Async file upload denied for archived site")
	}
	if site.Runtime == "asp" {
		return fail(&fsmanager.Error{Code: "unsupported_runtime", Message: "fs.manager is not supported on Classic ASP"}, "Async file upload unsupported")
	}
	if !site.CredentialBound {
		return fail(ErrCredentialUnbound, "Async file upload denied before credential binding")
	}
	if strings.TrimSpace(site.Endpoint) == "" {
		return fail(fmt.Errorf("%w: site endpoint is not configured", ErrInvalidInput), "Async file upload rejected")
	}
	if err := validateTransferCarrierForSite(site, TransferDirectionUpload, in.ChunkSize); err != nil {
		return fail(err, "Async file upload exceeds traffic carrier limit")
	}
	if !in.Overwrite {
		exists, existsErr := s.FilePathExistsWithRoots(ctx, site.ID, in.RemotePath, in.AllowedRoots)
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
	now := nowRFC3339()
	taskID := newID("xfer")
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
			ChecksumAlgorithm: in.ChecksumAlgorithm,
			VerifyChecksum:    in.ChecksumAlgorithm != fsmanager.ChecksumNone,
			TotalBytes:        in.TotalBytes,
			TotalChunks:       calcTransferTotalChunks(in.TotalBytes, in.ChunkSize),
			CreatedAt:         now,
			UpdatedAt:         now,
		},
		actor:        actor,
		allowedRoots: append([]string(nil), in.AllowedRoots...),
		stagedPath:   in.StagedFilePath,
	}

	s.transfers.mu.Lock()
	if s.transfers.closed {
		s.transfers.mu.Unlock()
		return fail(errors.New("service is shutting down"), "Async file upload rejected during shutdown")
	}
	s.transfers.tasks[taskID] = entry
	s.transfers.order = append(s.transfers.order, taskID)
	s.transfers.dispatchSiteLocked(site.ID)
	snap, artifactPath := s.transfers.snapshotEntryNoStatLocked(entry)
	s.transfers.mu.Unlock()
	hydrateArtifactAvailability(&snap, artifactPath)

	params["transfer_id"] = taskID
	s.logActivityWithDetails(ctx, actor, "file.upload", site.ID, reqPath, "allow", "queued", &store.ActivityDetails{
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

func (s *Service) StartFileDownloadTransfer(ctx context.Context, actor Actor, siteID string, in StartDownloadTransferInput) (*FileTransferTask, error) {
	reqPath := sanitizePath(in.RemotePath)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileRead, in.AllowedRoots)
	params := map[string]any{
		"requested_path":     reqPath,
		"destination":        string(in.Destination),
		"save_as":            filepath.Base(strings.TrimSpace(in.SaveAs)),
		"chunk_size":         in.ChunkSize,
		"checksum_algorithm": string(in.ChecksumAlgorithm),
		"verify_checksum":    in.ChecksumAlgorithm != fsmanager.ChecksumNone,
		"async":              true,
	}

	fail := func(err error, summary string) (*FileTransferTask, error) {
		s.logActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    summary,
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}

	if strings.TrimSpace(in.RemotePath) == "" {
		return fail(fmt.Errorf("%w: path is required", ErrInvalidInput), "Async file download rejected")
	}
	if in.Destination != TransferDestWorkspace && in.Destination != TransferDestBrowser {
		return fail(fmt.Errorf("%w: destination must be workspace or browser", ErrInvalidInput), "Async file download rejected")
	}
	if err := fsmanager.ValidateTransferOptions(fsmanager.TransferOptions{
		ChunkSize:         in.ChunkSize,
		ChecksumAlgorithm: in.ChecksumAlgorithm,
	}); err != nil {
		return fail(fmt.Errorf("%w: %s", ErrInvalidInput, err.Error()), "Async file download rejected")
	}
	if err := fsmanager.CheckAllowedRoots(in.RemotePath, in.AllowedRoots); err != nil {
		return fail(err, "Async file download denied")
	}
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return fail(err, "Async file download denied or failed")
	}
	if site.ArchivedAt != nil {
		return fail(ErrSiteArchived, "Async file download denied for archived site")
	}
	if site.Runtime == "asp" {
		return fail(&fsmanager.Error{Code: "unsupported_runtime", Message: "fs.manager is not supported on Classic ASP"}, "Async file download unsupported")
	}
	if !site.CredentialBound {
		return fail(ErrCredentialUnbound, "Async file download denied before credential binding")
	}
	if strings.TrimSpace(site.Endpoint) == "" {
		return fail(fmt.Errorf("%w: site endpoint is not configured", ErrInvalidInput), "Async file download rejected")
	}
	if err := validateTransferCarrierForSite(site, TransferDirectionDownload, in.ChunkSize); err != nil {
		return fail(err, "Async file download exceeds traffic carrier limit")
	}

	fileName := remoteBaseName(in.RemotePath)
	saveAs := strings.TrimSpace(in.SaveAs)
	if saveAs == "" {
		saveAs = fileName
	}

	taskID := newID("xfer")
	var targetLocalPath string
	var stagedPath string
	if in.Destination == TransferDestWorkspace {
		safeDest, err := fsmanager.EnsureWithinLocalDir(s.downloadsDir, saveAs)
		if err != nil {
			return fail(err, "Async file download destination rejected")
		}
		targetLocalPath = safeDest
	} else {
		saveAs = remoteBaseName(saveAs)
		stageDir, err := s.transfers.ensureStagingDir()
		if err != nil {
			return fail(err, "Async file download staging failed")
		}
		stagedPath = filepath.Join(stageDir, "dl-"+taskID+".bin")
	}

	now := nowRFC3339()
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
			ChecksumAlgorithm: in.ChecksumAlgorithm,
			VerifyChecksum:    in.ChecksumAlgorithm != fsmanager.ChecksumNone,
			CreatedAt:         now,
			UpdatedAt:         now,
		},
		actor:           actor,
		allowedRoots:    append([]string(nil), in.AllowedRoots...),
		stagedPath:      stagedPath,
		targetLocalPath: targetLocalPath,
	}

	s.transfers.mu.Lock()
	if s.transfers.closed {
		s.transfers.mu.Unlock()
		return fail(errors.New("service is shutting down"), "Async file download rejected during shutdown")
	}
	s.transfers.tasks[taskID] = entry
	s.transfers.order = append(s.transfers.order, taskID)
	s.transfers.dispatchSiteLocked(site.ID)
	snap, artifactPath := s.transfers.snapshotEntryNoStatLocked(entry)
	s.transfers.mu.Unlock()
	hydrateArtifactAvailability(&snap, artifactPath)

	params["transfer_id"] = taskID
	s.logActivityWithDetails(ctx, actor, "file.download", site.ID, reqPath, "allow", "queued", &store.ActivityDetails{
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

func (s *Service) ListFileTransfers(ctx context.Context, siteID, directionFilter, statusFilter string) (*FileTransferListResponse, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	dirClean := strings.ToLower(strings.TrimSpace(directionFilter))
	if dirClean != "" && dirClean != string(TransferDirectionUpload) && dirClean != string(TransferDirectionDownload) {
		return nil, fmt.Errorf("%w: direction must be upload or download", ErrInvalidInput)
	}
	stClean := strings.ToLower(strings.TrimSpace(statusFilter))
	switch stClean {
	case "", "active", string(TransferStatusQueued), string(TransferStatusRunning), string(TransferStatusCompleted), string(TransferStatusFailed), string(TransferStatusCanceled):
	default:
		return nil, fmt.Errorf("%w: unsupported status filter %q", ErrInvalidInput, statusFilter)
	}

	out := &FileTransferListResponse{
		Transfers: make([]FileTransferTask, 0),
	}
	type pendingStat struct {
		idx          int
		artifactPath string
	}
	var toStat []pendingStat

	s.transfers.mu.Lock()
	// Newest tasks first
	for i := len(s.transfers.order) - 1; i >= 0; i-- {
		entry := s.transfers.tasks[s.transfers.order[i]]
		if entry == nil || entry.task.SiteID != siteID {
			continue
		}
		snap, artifactPath := s.transfers.snapshotEntryNoStatLocked(entry)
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
	s.transfers.mu.Unlock()

	for _, item := range toStat {
		hydrateArtifactAvailability(&out.Transfers[item.idx], item.artifactPath)
	}
	return out, nil
}

func (s *Service) GetFileTransfer(ctx context.Context, siteID, taskID string) (*FileTransferTask, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	s.transfers.mu.Lock()
	entry := s.transfers.tasks[strings.TrimSpace(taskID)]
	if entry == nil || entry.task.SiteID != siteID {
		s.transfers.mu.Unlock()
		return nil, store.ErrNotFound
	}
	snap, artifactPath := s.transfers.snapshotEntryNoStatLocked(entry)
	s.transfers.mu.Unlock()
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

func (s *Service) CancelFileTransfer(ctx context.Context, actor Actor, siteID, taskID string) (*FileTransferTask, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, "file.transfer.cancel", siteID, "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Cancel file transfer failed",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  errorResultDetails(err),
		})
		return nil, err
	}

	s.transfers.mu.Lock()
	entry := s.transfers.tasks[strings.TrimSpace(taskID)]
	if entry == nil || entry.task.SiteID != siteID {
		s.transfers.mu.Unlock()
		s.logActivityWithDetails(ctx, actor, "file.transfer.cancel", siteID, "", "deny", "not_found", &store.ActivityDetails{
			Summary: "Cancel file transfer failed",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  errorResultDetails(store.ErrNotFound),
		})
		return nil, store.ErrNotFound
	}

	var cancelFn context.CancelFunc
	now := nowRFC3339()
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
	case TransferStatusRunning:
		entry.task.Status = TransferStatusCanceled
		entry.task.ErrorCode = "canceled"
		entry.task.ErrorMessage = "transfer canceled by user"
		entry.task.FinishedAt = now
		entry.task.UpdatedAt = now
		entry.task.SpeedBytesPerSec = 0
		entry.task.ArtifactAvailable = false
		entry.task.CanRetry = entry.task.Direction == TransferDirectionDownload || entry.stagedPath != ""
		cancelFn = entry.cancel
	default:
		// Already terminal -> idempotent return
	}
	snap, artifactPath := s.transfers.snapshotEntryNoStatLocked(entry)
	s.transfers.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	hydrateArtifactAvailability(&snap, artifactPath)

	s.logActivityWithDetails(ctx, actor, "file.transfer.cancel", siteID, sanitizePath(snap.RemotePath), "allow", "ok", &store.ActivityDetails{
		Summary:    "Canceled file transfer task",
		Params:     map[string]any{"transfer_id": snap.ID, "direction": string(snap.Direction)},
		TargetPath: sanitizePath(snap.RemotePath),
		Result:     map[string]any{"status": string(snap.Status)},
	})
	return &snap, nil
}

func (s *Service) RetryFileTransfer(ctx context.Context, actor Actor, siteID, taskID string, in RetryTransferInput) (*FileTransferTask, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.upload", siteID, "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Retry file transfer failed",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  errorResultDetails(err),
		})
		return nil, err
	}
	if site.ArchivedAt != nil {
		s.logActivityWithDetails(ctx, actor, "file.upload", siteID, "", "deny", errorCodeOf(ErrSiteArchived), &store.ActivityDetails{
			Summary: "Retry file transfer denied for archived site",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  errorResultDetails(ErrSiteArchived),
		})
		return nil, ErrSiteArchived
	}

	cleanTaskID := strings.TrimSpace(taskID)
	s.transfers.mu.Lock()
	entry := s.transfers.tasks[cleanTaskID]
	if entry == nil || entry.task.SiteID != siteID {
		s.transfers.mu.Unlock()
		s.logActivityWithDetails(ctx, actor, "file.upload", siteID, "", "deny", "not_found", &store.ActivityDetails{
			Summary: "Retry file transfer failed",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  errorResultDetails(store.ErrNotFound),
		})
		return nil, store.ErrNotFound
	}
	action := "file.upload"
	if entry.task.Direction == TransferDirectionDownload {
		action = "file.download"
	}
	if entry.task.Status == TransferStatusQueued || entry.task.Status == TransferStatusRunning {
		remotePath := entry.task.RemotePath
		s.transfers.mu.Unlock()
		err := fmt.Errorf("%w: active transfer cannot be retried", store.ErrConflict)
		s.logActivityWithDetails(ctx, actor, action, siteID, sanitizePath(remotePath), "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Retry file transfer rejected",
			Params:  map[string]any{"transfer_id": taskID},
			Result:  errorResultDetails(err),
		})
		return nil, err
	}
	if entry.inFlight && entry.workerDone != nil {
		doneCh := entry.workerDone
		s.transfers.mu.Unlock()
		if !waitWorkerStop(ctx, doneCh, 2*time.Second) {
			err := fmt.Errorf("%w: transfer is still stopping; try again shortly", store.ErrConflict)
			s.logActivityWithDetails(ctx, actor, action, siteID, "", "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary: "Retry file transfer rejected",
				Params:  map[string]any{"transfer_id": taskID},
				Result:  errorResultDetails(err),
			})
			return nil, err
		}
		s.transfers.mu.Lock()
		entry = s.transfers.tasks[cleanTaskID]
		if entry == nil || entry.deleted || entry.task.SiteID != siteID {
			s.transfers.mu.Unlock()
			return nil, store.ErrNotFound
		}
		if entry.inFlight || entry.task.Status == TransferStatusQueued || entry.task.Status == TransferStatusRunning {
			remotePath := entry.task.RemotePath
			s.transfers.mu.Unlock()
			err := fmt.Errorf("%w: active transfer cannot be retried", store.ErrConflict)
			s.logActivityWithDetails(ctx, actor, action, siteID, sanitizePath(remotePath), "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary: "Retry file transfer rejected",
				Params:  map[string]any{"transfer_id": taskID},
				Result:  errorResultDetails(err),
			})
			return nil, err
		}
	}

	nextChunkSize := entry.task.ChunkSize
	if in.ChunkSize != nil {
		nextChunkSize = *in.ChunkSize
	}
	nextAlgo := entry.task.ChecksumAlgorithm
	if in.ChecksumAlgorithm != nil {
		nextAlgo = *in.ChecksumAlgorithm
	}
	if err := fsmanager.ValidateTransferOptions(fsmanager.TransferOptions{
		ChunkSize:         nextChunkSize,
		ChecksumAlgorithm: nextAlgo,
	}); err != nil {
		remotePath := entry.task.RemotePath
		s.transfers.mu.Unlock()
		invErr := fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
		s.logActivityWithDetails(ctx, actor, action, siteID, sanitizePath(remotePath), "deny", errorCodeOf(invErr), &store.ActivityDetails{
			Summary: "Retry file transfer rejected",
			Params:  map[string]any{"transfer_id": taskID, "chunk_size": nextChunkSize, "checksum_algorithm": string(nextAlgo)},
			Result:  errorResultDetails(invErr),
		})
		return nil, invErr
	}
	if err := validateTransferCarrierForSite(site, entry.task.Direction, nextChunkSize); err != nil {
		remotePath := entry.task.RemotePath
		s.transfers.mu.Unlock()
		s.logActivityWithDetails(ctx, actor, action, siteID, sanitizePath(remotePath), "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Retry file transfer exceeds traffic carrier limit",
			Params:  map[string]any{"transfer_id": taskID, "chunk_size": nextChunkSize, "checksum_algorithm": string(nextAlgo)},
			Result:  errorResultDetails(err),
		})
		return nil, err
	}

	if entry.task.Direction == TransferDirectionUpload {
		stagedPath := entry.stagedPath
		remotePath := entry.task.RemotePath
		overwrite := entry.task.Overwrite
		allowedRoots := append([]string(nil), entry.allowedRoots...)
		if stagedPath == "" {
			s.transfers.mu.Unlock()
			err := fmt.Errorf("%w: upload payload is no longer available for retry; select the file again", store.ErrConflict)
			s.logActivityWithDetails(ctx, actor, action, siteID, sanitizePath(remotePath), "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary: "Retry file upload rejected",
				Params:  map[string]any{"transfer_id": taskID},
				Result:  errorResultDetails(err),
			})
			return nil, err
		}
		s.transfers.mu.Unlock()

		if _, statErr := os.Stat(stagedPath); statErr != nil {
			s.transfers.mu.Lock()
			if cur := s.transfers.tasks[cleanTaskID]; cur == entry && cur.stagedPath == stagedPath {
				cur.stagedPath = ""
				cur.task.CanRetry = false
			}
			s.transfers.mu.Unlock()
			err := fmt.Errorf("%w: upload payload is no longer available for retry; select the file again", store.ErrConflict)
			s.logActivityWithDetails(ctx, actor, action, siteID, sanitizePath(remotePath), "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary: "Retry file upload rejected",
				Params:  map[string]any{"transfer_id": taskID},
				Result:  errorResultDetails(err),
			})
			return nil, err
		}
		if !overwrite {
			exists, existsErr := s.FilePathExistsWithRoots(ctx, site.ID, remotePath, allowedRoots)
			if existsErr != nil {
				s.logActivityWithDetails(ctx, actor, action, siteID, sanitizePath(remotePath), decisionForFileErr(existsErr), errorCodeOf(existsErr), &store.ActivityDetails{
					Summary: "Retry file upload conflict check failed",
					Params:  map[string]any{"transfer_id": taskID},
					Result:  errorResultDetails(existsErr),
				})
				return nil, existsErr
			}
			if exists {
				conflictErr := &fsmanager.Error{Code: "already_exists", Message: "file already exists: " + remotePath}
				s.logActivityWithDetails(ctx, actor, action, siteID, sanitizePath(remotePath), "allow", conflictErr.Code, &store.ActivityDetails{
					Summary: "Retry file upload conflict",
					Params:  map[string]any{"transfer_id": taskID},
					Result:  errorResultDetails(conflictErr),
				})
				return nil, conflictErr
			}
		}

		s.transfers.mu.Lock()
		entry = s.transfers.tasks[cleanTaskID]
		if entry == nil || entry.deleted || entry.task.SiteID != siteID {
			s.transfers.mu.Unlock()
			return nil, store.ErrNotFound
		}
		if entry.inFlight || entry.task.Status == TransferStatusQueued || entry.task.Status == TransferStatusRunning {
			s.transfers.mu.Unlock()
			return nil, fmt.Errorf("%w: active transfer cannot be retried", store.ErrConflict)
		}
	}

	if entry.task.Direction == TransferDirectionDownload && entry.task.Destination == TransferDestBrowser {
		stageDir, err := s.transfers.ensureStagingDir()
		if err != nil {
			s.transfers.mu.Unlock()
			return nil, err
		}
		entry.stagedPath = filepath.Join(stageDir, "dl-"+entry.task.ID+".bin")
	}

	now := nowRFC3339()
	entry.actor = actor
	entry.task.ChunkSize = nextChunkSize
	entry.task.ChecksumAlgorithm = nextAlgo
	entry.task.VerifyChecksum = nextAlgo != fsmanager.ChecksumNone
	entry.task.Status = TransferStatusQueued
	entry.task.ErrorCode = ""
	entry.task.ErrorMessage = ""
	entry.task.StartedAt = ""
	entry.task.FinishedAt = ""
	entry.task.UpdatedAt = now
	entry.task.TransferredBytes = 0
	entry.task.CompletedChunks = 0
	entry.task.SpeedBytesPerSec = 0
	entry.task.Checksum = ""
	entry.task.SHA256 = ""
	entry.task.MD5 = ""
	entry.task.ChecksumVerified = false
	entry.task.ArtifactAvailable = false
	entry.task.CanRetry = false
	if entry.task.Direction == TransferDirectionUpload {
		entry.task.TotalChunks = calcTransferTotalChunks(entry.task.TotalBytes, nextChunkSize)
	} else {
		entry.task.TotalBytes = 0
		entry.task.TotalChunks = 0
	}

	s.transfers.dispatchSiteLocked(site.ID)
	snap, artifactPath := s.transfers.snapshotEntryNoStatLocked(entry)
	s.transfers.mu.Unlock()
	hydrateArtifactAvailability(&snap, artifactPath)

	s.logActivityWithDetails(ctx, actor, action, site.ID, sanitizePath(snap.RemotePath), "allow", "queued", &store.ActivityDetails{
		Summary:    "Retried async file transfer",
		Params:     map[string]any{"transfer_id": snap.ID, "chunk_size": snap.ChunkSize, "checksum_algorithm": string(snap.ChecksumAlgorithm)},
		TargetPath: sanitizePath(snap.RemotePath),
		Result:     map[string]any{"status": string(snap.Status)},
		HighRisk:   snap.Direction == TransferDirectionUpload,
	})
	return &snap, nil
}

func (s *Service) DeleteFileTransfer(ctx context.Context, siteID, taskID string) error {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return err
	}
	cleanTaskID := strings.TrimSpace(taskID)
	s.transfers.mu.Lock()
	entry := s.transfers.tasks[cleanTaskID]
	if entry == nil || entry.task.SiteID != siteID {
		s.transfers.mu.Unlock()
		return store.ErrNotFound
	}
	if !isTerminalTransferStatus(entry.task.Status) {
		s.transfers.mu.Unlock()
		return fmt.Errorf("%w: cancel active transfer before deleting", store.ErrConflict)
	}
	if entry.inFlight && entry.workerDone != nil {
		doneCh := entry.workerDone
		s.transfers.mu.Unlock()
		if !waitWorkerStop(ctx, doneCh, 2*time.Second) {
			return fmt.Errorf("%w: transfer is still stopping; try again shortly", store.ErrConflict)
		}
		s.transfers.mu.Lock()
		entry = s.transfers.tasks[cleanTaskID]
		if entry == nil || entry.task.SiteID != siteID {
			s.transfers.mu.Unlock()
			return store.ErrNotFound
		}
		if entry.inFlight || !isTerminalTransferStatus(entry.task.Status) {
			s.transfers.mu.Unlock()
			return fmt.Errorf("%w: cancel active transfer before deleting", store.ErrConflict)
		}
	}
	entry.deleted = true
	removePath := entry.stagedPath
	delete(s.transfers.tasks, entry.task.ID)
	kept := make([]string, 0, len(s.transfers.order))
	for _, id := range s.transfers.order {
		if id != entry.task.ID {
			kept = append(kept, id)
		}
	}
	s.transfers.order = kept
	s.transfers.mu.Unlock()

	if removePath != "" {
		_ = os.Remove(removePath)
	}
	return nil
}

func (s *Service) ClearFinishedFileTransfers(ctx context.Context, siteID string) (int, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return 0, err
	}
	s.transfers.mu.Lock()
	var removePaths []string
	kept := make([]string, 0, len(s.transfers.order))
	removed := 0
	for _, id := range s.transfers.order {
		entry := s.transfers.tasks[id]
		if entry == nil {
			continue
		}
		if entry.task.SiteID == siteID && isTerminalTransferStatus(entry.task.Status) {
			entry.deleted = true
			if !entry.inFlight && entry.stagedPath != "" {
				removePaths = append(removePaths, entry.stagedPath)
			}
			delete(s.transfers.tasks, id)
			removed++
			continue
		}
		kept = append(kept, id)
	}
	s.transfers.order = kept
	s.transfers.mu.Unlock()

	for _, p := range removePaths {
		_ = os.Remove(p)
	}
	return removed, nil
}

func (s *Service) GetFileTransferArtifact(ctx context.Context, siteID, taskID string) (*TransferArtifact, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	s.transfers.mu.Lock()
	entry := s.transfers.tasks[strings.TrimSpace(taskID)]
	if entry == nil || entry.task.SiteID != siteID {
		s.transfers.mu.Unlock()
		return nil, store.ErrNotFound
	}
	if entry.task.Direction != TransferDirectionDownload || entry.task.Status != TransferStatusCompleted {
		s.transfers.mu.Unlock()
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
	s.transfers.mu.Unlock()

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
