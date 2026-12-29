package transfers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/carrier"
	"noone/internal/comm/traffic"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

// Host defines the narrow control-plane dependencies needed by the transfers engine.
type Host interface {
	hostdeps.CoreHost
	hostdeps.ActivityHost
	NewFSClient(ctx context.Context, siteID string) (*store.Site, *fsmanager.Client, context.CancelFunc, error)
	FilePathExistsWithRoots(ctx context.Context, siteID, remotePath string, allowedRoots []string) (bool, error)
	UploadPayloadSplitBytes(ctx context.Context, siteID string) int
	HasUploadURLPool(ctx context.Context, siteID string) bool
	PersistFileTransferSnapshot(task FileTransferTask)
	DecisionForFileErr(err error) string
}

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

type ConflictPolicy string

const (
	ConflictAsk       ConflictPolicy = "ask"
	ConflictOverwrite ConflictPolicy = "overwrite"
	ConflictSkip      ConflictPolicy = "skip"
	ConflictRename    ConflictPolicy = "rename"
)

func ParseConflictPolicy(raw string) (ConflictPolicy, error) {
	clean := ConflictPolicy(strings.ToLower(strings.TrimSpace(raw)))
	switch clean {
	case "", ConflictAsk, ConflictOverwrite, ConflictSkip, ConflictRename:
		return clean, nil
	default:
		return "", fmt.Errorf("unsupported conflict_policy %q", raw)
	}
}

type FileTransferTask struct {
	ID                             string                         `json:"id"`
	SiteID                         string                         `json:"site_id"`
	SiteName                       string                         `json:"site_name,omitempty"`
	Direction                      TransferDirection              `json:"direction"`
	Destination                    TransferDestination            `json:"destination"`
	Status                         TransferStatus                 `json:"status"`
	FileName                       string                         `json:"file_name"`
	RemotePath                     string                         `json:"remote_path"`
	ResolvedRemotePath             string                         `json:"resolved_remote_path,omitempty"`
	LocalPath                      string                         `json:"local_path,omitempty"`
	SaveAs                         string                         `json:"save_as,omitempty"`
	CreateParents                  bool                           `json:"create_parents,omitempty"`
	Overwrite                      bool                           `json:"overwrite,omitempty"`
	ConflictPolicy                 ConflictPolicy                 `json:"conflict_policy,omitempty"`
	ChunkSize                      int                            `json:"chunk_size"`
	RandomChunkSize                bool                           `json:"random_chunk_size,omitempty"`
	MinChunkSize                   int                            `json:"min_chunk_size,omitempty"`
	MaxChunkSize                   int                            `json:"max_chunk_size,omitempty"`
	DelayEnabled                   bool                           `json:"delay_enabled,omitempty"`
	MinDelayMS                     int                            `json:"min_delay_ms,omitempty"`
	MaxDelayMS                     int                            `json:"max_delay_ms,omitempty"`
	TransportMode                  fsmanager.TransportMode        `json:"transport_mode,omitempty"`
	MaxRateKiBps                   int                            `json:"max_rate_kibps,omitempty"`
	ChunkMaxRetries                int                            `json:"chunk_max_retries"`
	ChunkTimeoutMS                 int                            `json:"chunk_timeout_ms,omitempty"`
	RetryBackoffBaseMS             int                            `json:"retry_backoff_base_ms,omitempty"`
	RetryBackoffMaxMS              int                            `json:"retry_backoff_max_ms,omitempty"`
	RetryBackoffJitter             *bool                          `json:"retry_backoff_jitter,omitempty"`
	AdaptiveChunkDowngrade         *bool                          `json:"adaptive_chunk_downgrade,omitempty"`
	PinUploadEndpoint              *bool                          `json:"pin_upload_endpoint,omitempty"`
	NodeAffinityRetries            *int                           `json:"node_affinity_retries,omitempty"`
	RemoteStagingMode              fsmanager.RemoteStagingMode    `json:"remote_staging_mode,omitempty"`
	RemoteTempDir                  string                         `json:"remote_temp_dir,omitempty"`
	DirectTransferThresholdBytes   int                            `json:"direct_transfer_threshold_bytes,omitempty"`
	PersistPartOnRestart           bool                           `json:"persist_part_on_restart,omitempty"`
	PreserveMtime                  bool                           `json:"preserve_mtime,omitempty"`
	SourceMtime                    int64                          `json:"source_mtime,omitempty"`
	EffectiveSplitCapBytes         int                            `json:"effective_split_cap_bytes,omitempty"`
	EffectiveChunkSize             int                            `json:"effective_chunk_size,omitempty"`
	NodeAffinityMismatches         int                            `json:"node_affinity_mismatches,omitempty"`
	ChecksumAlgorithm              fsmanager.ChecksumAlgorithm    `json:"checksum_algorithm"`
	VerifyChecksum                 bool                           `json:"verify_checksum"`
	VerifyPerChunk                 bool                           `json:"verify_per_chunk,omitempty"`
	SeparateHashThresholdBytes     int64                          `json:"separate_hash_threshold_bytes,omitempty"`
	Checksum                       string                         `json:"checksum,omitempty"`
	SHA256                         string                         `json:"sha256,omitempty"`
	MD5                            string                         `json:"md5,omitempty"`
	ChecksumVerified               bool                           `json:"checksum_verified"`
	TotalBytes                     int64                          `json:"total_bytes"`
	TransferredBytes               int64                          `json:"transferred_bytes"`
	TotalChunks                    int                            `json:"total_chunks"`
	CompletedChunks                int                            `json:"completed_chunks"`
	SpeedBytesPerSec               int64                          `json:"speed_bytes_per_sec"`
	ErrorCode                      string                         `json:"error_code,omitempty"`
	ErrorMessage                   string                         `json:"error_message,omitempty"`
	ArtifactAvailable              bool                           `json:"artifact_available"`
	CanRetry                       bool                           `json:"can_retry"`
	Resumable                      bool                           `json:"resumable"`
	ResumeOffset                   int64                          `json:"resume_offset,omitempty"`
	RetryCount                     int                            `json:"retry_count,omitempty"`
	ChunkEvents                    []fsmanager.TransferChunkEvent `json:"chunk_events,omitempty"`
	PersistedUploadID              string                         `json:"persisted_upload_id,omitempty"`
	PersistedStagedPath            string                         `json:"persisted_staged_path,omitempty"`
	PersistedPartPath              string                         `json:"persisted_part_path,omitempty"`
	PersistedResumeCompletedChunks int                            `json:"persisted_resume_completed_chunks,omitempty"`
	PersistedResumeFileSize        int64                          `json:"persisted_resume_file_size,omitempty"`
	PersistedResumeFileMtime       int64                          `json:"persisted_resume_file_mtime,omitempty"`
	CreatedAt                      string                         `json:"created_at"`
	StartedAt                      string                         `json:"started_at,omitempty"`
	FinishedAt                     string                         `json:"finished_at,omitempty"`
	UpdatedAt                      string                         `json:"updated_at"`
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
	RemotePath                   string
	FileName                     string
	StagedFilePath               string
	TotalBytes                   int64
	CreateParents                bool
	Overwrite                    bool
	ConflictPolicy               ConflictPolicy
	ChunkSize                    int
	RandomChunkSize              bool
	MinChunkSizeBytes            int
	MaxChunkSizeBytes            int
	DelayEnabled                 bool
	MinDelayMS                   int
	MaxDelayMS                   int
	TransportMode                fsmanager.TransportMode
	MaxRateKiBps                 int
	ChunkMaxRetries              *int
	ChunkTimeoutMS               int
	RetryBackoffBaseMS           int
	RetryBackoffMaxMS            int
	RetryBackoffJitter           *bool
	AdaptiveChunkDowngrade       *bool
	PinUploadEndpoint            *bool
	NodeAffinityRetries          *int
	RemoteStagingMode            fsmanager.RemoteStagingMode
	RemoteTempDir                string
	DirectTransferThresholdBytes int
	PersistPartOnRestart         bool
	PreserveMtime                bool
	SourceMtime                  int64
	ChecksumAlgorithm            fsmanager.ChecksumAlgorithm
	VerifyPerChunk               bool
	SeparateHashThresholdBytes   int64
	AllowedRoots                 []string
}

type StartDownloadTransferInput struct {
	RemotePath                 string
	Destination                TransferDestination
	SaveAs                     string
	ConflictPolicy             ConflictPolicy
	ChunkSize                  int
	RandomChunkSize            bool
	MinChunkSizeBytes          int
	MaxChunkSizeBytes          int
	DelayEnabled               bool
	MinDelayMS                 int
	MaxDelayMS                 int
	TransportMode              fsmanager.TransportMode
	MaxRateKiBps               int
	ChunkMaxRetries            *int
	ChunkTimeoutMS             int
	RetryBackoffBaseMS         int
	RetryBackoffMaxMS          int
	RetryBackoffJitter         *bool
	AdaptiveChunkDowngrade     *bool
	PersistPartOnRestart       bool
	PreserveMtime              bool
	ChecksumAlgorithm          fsmanager.ChecksumAlgorithm
	VerifyPerChunk             bool
	SeparateHashThresholdBytes int64
	AllowedRoots               []string
}

type RetryTransferInput struct {
	ChunkSize                    *int
	RandomChunkSize              *bool
	MinChunkSizeBytes            *int
	MaxChunkSizeBytes            *int
	DelayEnabled                 *bool
	MinDelayMS                   *int
	MaxDelayMS                   *int
	TransportMode                *fsmanager.TransportMode
	MaxRateKiBps                 *int
	ChunkMaxRetries              *int
	ChunkTimeoutMS               *int
	RetryBackoffBaseMS           *int
	RetryBackoffMaxMS            *int
	RetryBackoffJitter           *bool
	AdaptiveChunkDowngrade       *bool
	PinUploadEndpoint            *bool
	NodeAffinityRetries          *int
	RemoteStagingMode            *fsmanager.RemoteStagingMode
	RemoteTempDir                *string
	DirectTransferThresholdBytes *int
	PersistPartOnRestart         *bool
	PreserveMtime                *bool
	ChecksumAlgorithm            *fsmanager.ChecksumAlgorithm
	VerifyPerChunk               *bool
	SeparateHashThresholdBytes   *int64
	Restart                      bool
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
	maxChunkEventsPerTask                = 40
	maxAnomalyChunkEventsPerTask         = 16
)

func cloneBoolPtr(v *bool) *bool {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func boolPtrOrTrue(v *bool) *bool {
	if v != nil {
		return cloneBoolPtr(v)
	}
	c := true
	return &c
}

func intPtrOrDefaultAffinity(v *int) *int {
	if v != nil {
		return cloneIntPtr(v)
	}
	c := fsmanager.DefaultNodeAffinityRetry
	return &c
}

func appendBoundedChunkEvent(events []fsmanager.TransferChunkEvent, ev fsmanager.TransferChunkEvent) []fsmanager.TransferChunkEvent {
	events = append(events, ev)
	if len(events) <= maxChunkEventsPerTask {
		return events
	}
	var anomalyIdx []int
	var okIdx []int
	for i, item := range events {
		if item.Status != "ok" {
			anomalyIdx = append(anomalyIdx, i)
		} else {
			okIdx = append(okIdx, i)
		}
	}
	if len(anomalyIdx) > maxAnomalyChunkEventsPerTask {
		anomalyIdx = anomalyIdx[len(anomalyIdx)-maxAnomalyChunkEventsPerTask:]
	}
	okBudget := maxChunkEventsPerTask - len(anomalyIdx)
	if len(okIdx) > okBudget {
		okIdx = okIdx[len(okIdx)-okBudget:]
	}
	keep := make(map[int]struct{}, len(anomalyIdx)+len(okIdx))
	for _, i := range anomalyIdx {
		keep[i] = struct{}{}
	}
	for _, i := range okIdx {
		keep[i] = struct{}{}
	}
	out := make([]fsmanager.TransferChunkEvent, 0, len(keep))
	for i, item := range events {
		if _, exists := keep[i]; exists {
			out = append(out, item)
		}
	}
	return out
}

func makeRenamedRemotePath(remotePath string, seq int) string {
	trimmed := strings.TrimSpace(remotePath)
	sep := "/"
	if strings.Contains(trimmed, `\`) && !strings.Contains(trimmed, "/") {
		sep = `\`
	}
	idx := strings.LastIndex(trimmed, sep)
	var dir, base string
	if idx >= 0 {
		dir = trimmed[:idx+1]
		base = trimmed[idx+1:]
	} else {
		base = trimmed
	}
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem = base
		ext = ""
	}
	return fmt.Sprintf("%s%s_%d%s", dir, stem, seq, ext)
}

func makeRenamedLocalSaveAs(saveAs string, seq int) string {
	dir := filepath.Dir(saveAs)
	base := filepath.Base(saveAs)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem = base
		ext = ""
	}
	candidate := fmt.Sprintf("%s_%d%s", stem, seq, ext)
	if dir == "." || dir == "" {
		return candidate
	}
	return filepath.Join(dir, candidate)
}

func (t *FileTransferTask) ToFSManagerOptions() fsmanager.TransferOptions {
	opts := fsmanager.TransferOptions{
		ChunkSize:                    t.ChunkSize,
		RandomChunkSize:              t.RandomChunkSize,
		MinChunkSizeBytes:            t.MinChunkSize,
		MaxChunkSizeBytes:            t.MaxChunkSize,
		DelayEnabled:                 t.DelayEnabled,
		MinDelayMS:                   t.MinDelayMS,
		MaxDelayMS:                   t.MaxDelayMS,
		TransportMode:                t.TransportMode,
		MaxRateKiBps:                 t.MaxRateKiBps,
		ChecksumAlgorithm:            t.ChecksumAlgorithm,
		VerifyPerChunk:               t.VerifyPerChunk,
		SeparateHashThresholdBytes:   t.SeparateHashThresholdBytes,
		ChunkMaxRetries:              t.ChunkMaxRetries,
		ChunkTimeoutMS:               t.ChunkTimeoutMS,
		ChunkRetryJitter:             cloneBoolPtr(t.RetryBackoffJitter),
		AdaptiveChunkDowngrade:       cloneBoolPtr(t.AdaptiveChunkDowngrade),
		PinUploadEndpoint:            cloneBoolPtr(t.PinUploadEndpoint),
		NodeAffinityRetries:          cloneIntPtr(t.NodeAffinityRetries),
		RemoteStagingMode:            t.RemoteStagingMode,
		RemoteTempDir:                t.RemoteTempDir,
		DirectTransferThresholdBytes: t.DirectTransferThresholdBytes,
		PreserveMtime:                t.PreserveMtime,
		SourceMtime:                  t.SourceMtime,
	}
	if t.RetryBackoffBaseMS > 0 {
		opts.ChunkRetryBackoff = time.Duration(t.RetryBackoffBaseMS) * time.Millisecond
	}
	if t.RetryBackoffMaxMS > 0 {
		opts.ChunkRetryMaxBackoff = time.Duration(t.RetryBackoffMaxMS) * time.Millisecond
	}
	return opts
}

func clearPersistedCheckpointFields(task *FileTransferTask) {
	task.PersistedUploadID = ""
	task.PersistedStagedPath = ""
	task.PersistedPartPath = ""
	task.PersistedResumeCompletedChunks = 0
	task.PersistedResumeFileSize = 0
	task.PersistedResumeFileMtime = 0
}

type transferEntry struct {
	task                  FileTransferTask
	actor                 hostdeps.Actor
	allowedRoots          []string
	stagedPath            string
	targetLocalPath       string
	partPath              string
	uploadID              string
	hasRemoteUpload       bool
	resumeOffset          int64
	resumeCompletedChunks int
	resumeFileSize        int64
	resumeFileMtime       int64
	resumedBaseBytes      int64
	cancel                context.CancelFunc
	startedMono           time.Time
	inFlight              bool
	workerDone            chan struct{}
	deleted               bool
}

type remoteUploadAbortTarget struct {
	siteID        string
	uploadID      string
	remotePath    string
	stagingMode   fsmanager.RemoteStagingMode
	remoteTempDir string
	allowedRoots  []string
}

func makeAbortTargetFromEntry(entry *transferEntry) remoteUploadAbortTarget {
	return remoteUploadAbortTarget{
		siteID:        entry.task.SiteID,
		uploadID:      entry.uploadID,
		remotePath:    entry.task.RemotePath,
		stagingMode:   entry.task.RemoteStagingMode,
		remoteTempDir: entry.task.RemoteTempDir,
		allowedRoots:  append([]string(nil), entry.allowedRoots...),
	}
}

func calcTransferEstimatedChunks(totalBytes int64, chunkSize int, random bool, minChunk, maxChunk int) int {
	effective := chunkSize
	if random && minChunk > 0 && maxChunk >= minChunk {
		effective = (minChunk + maxChunk) / 2
	}
	return calcTransferTotalChunks(totalBytes, effective)
}

func IsTerminalTransferStatus(st TransferStatus) bool {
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

func resetEntryCheckpointLocked(entry *transferEntry) {
	entry.resumeOffset = 0
	entry.resumeCompletedChunks = 0
	entry.resumeFileSize = -1
	entry.resumeFileMtime = -1
	entry.resumedBaseBytes = 0
	entry.task.Resumable = false
	entry.task.ResumeOffset = 0
	clearPersistedCheckpointFields(&entry.task)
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

func ValidateTransferCarrierForSite(site *store.Site, direction TransferDirection, chunkSize int) error {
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
