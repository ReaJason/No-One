package transfers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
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
	ChunkMaxRetries    int                         `json:"chunk_max_retries"`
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
	Resumable          bool                        `json:"resumable"`
	ResumeOffset       int64                       `json:"resume_offset,omitempty"`
	RetryCount         int                         `json:"retry_count,omitempty"`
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
	ChunkMaxRetries   *int
	ChecksumAlgorithm fsmanager.ChecksumAlgorithm
	AllowedRoots      []string
}

type StartDownloadTransferInput struct {
	RemotePath        string
	Destination       TransferDestination
	SaveAs            string
	ChunkSize         int
	ChunkMaxRetries   *int
	ChecksumAlgorithm fsmanager.ChecksumAlgorithm
	AllowedRoots      []string
}

type RetryTransferInput struct {
	ChunkSize         *int
	ChunkMaxRetries   *int
	ChecksumAlgorithm *fsmanager.ChecksumAlgorithm
	Restart           bool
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
	siteID       string
	uploadID     string
	allowedRoots []string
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
