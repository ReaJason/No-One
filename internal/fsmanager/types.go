package fsmanager

import (
	"fmt"
	"strings"
	"time"
)

const (
	PluginID                     = "fs.manager"
	PluginVer                    = "1.4.0"
	MinChunkSize                 = 1024
	DefaultChunkSize             = 256 * 1024
	MaxChunkSize                 = 1024 * 1024
	maxUnaryFrameOverheadBytes   = 64 * 1024
	maxUnaryUploadHeadroomBytes  = 16 * 1024
	MaxWriteBytes                = 512 * 1024
	MaxReadBytes                 = 512 * 1024
	DefaultBinaryHexPreviewBytes = 256
)

var largeTransferSeparateHashThreshold int64 = 16 * 1024 * 1024

type ChecksumAlgorithm string

const (
	ChecksumNone   ChecksumAlgorithm = "none"
	ChecksumMD5    ChecksumAlgorithm = "md5"
	ChecksumSHA256 ChecksumAlgorithm = "sha256"
)

type TransportMode string

const (
	TransportModeAutoStream TransportMode = "auto_stream"
	TransportModeForceUnary TransportMode = "force_unary"
)

type RemoteStagingMode string

const (
	StagingSystemTmp RemoteStagingMode = "system_tmp"
	StagingTargetDir RemoteStagingMode = "target_dir"
	StagingCustomDir RemoteStagingMode = "custom_dir"
	StagingInPlace   RemoteStagingMode = "in_place"
)

type TransferChunkEvent struct {
	Index            int    `json:"index"`
	Offset           int64  `json:"offset"`
	Size             int    `json:"size"`
	TransferredBytes int64  `json:"transferred_bytes"`
	DelayMS          int    `json:"delay_ms,omitempty"`
	DurationMS       int    `json:"duration_ms,omitempty"`
	Attempt          int    `json:"attempt,omitempty"`
	Status           string `json:"status"`
	Message          string `json:"message,omitempty"`
}

type TransferOptions struct {
	ChunkSize                    int
	RandomChunkSize              bool
	MinChunkSizeBytes            int
	MaxChunkSizeBytes            int
	DelayEnabled                 bool
	MinDelayMS                   int
	MaxDelayMS                   int
	TransportMode                TransportMode
	MaxRateKiBps                 int
	ChecksumAlgorithm            ChecksumAlgorithm
	VerifyPerChunk               bool
	SeparateHashThresholdBytes   int64
	UploadID                     string
	Overwrite                    *bool
	DisableAutoAbort             bool
	ChunkMaxRetries              int
	ChunkTimeoutMS               int
	ChunkRetryBackoff            time.Duration
	ChunkRetryMaxBackoff         time.Duration
	ChunkRetryJitter             *bool
	AdaptiveChunkDowngrade       *bool
	PinUploadEndpoint            *bool
	NodeAffinityRetries          *int
	RemoteStagingMode            RemoteStagingMode
	RemoteTempDir                string
	DirectTransferThresholdBytes int
	PreserveMtime                bool
	SourceMtime                  int64
	ResumeOffset                 int64
	ResumeCompletedChunks        int
	PartFilePath                 string
	PreservePartOnError          bool
	PreservePartOnCancel         bool
	ExpectedFileSize             int64
	ExpectedMtime                int64
	ForceUnary                   bool
	OnCheckpoint                 func(TransferCheckpoint)
	OnChunkEvent                 func(TransferChunkEvent)
}

func (o TransferOptions) overwriteEnabled() bool {
	return o.Overwrite == nil || *o.Overwrite
}

func (o TransferOptions) EffectiveStagingMode() RemoteStagingMode {
	switch o.RemoteStagingMode {
	case StagingTargetDir, StagingCustomDir, StagingInPlace, StagingSystemTmp:
		return o.RemoteStagingMode
	default:
		return StagingSystemTmp
	}
}

func (o TransferOptions) EffectiveForceUnary() bool {
	return o.ForceUnary ||
		o.TransportMode == TransportModeForceUnary ||
		o.RandomChunkSize ||
		o.DelayEnabled ||
		o.VerifyPerChunk ||
		o.EffectiveStagingMode() != StagingSystemTmp
}

func (o TransferOptions) EffectiveMaxChunkBytes() int {
	if o.RandomChunkSize && o.MaxChunkSizeBytes > 0 {
		return o.MaxChunkSizeBytes
	}
	if o.ChunkSize > 0 {
		return o.ChunkSize
	}
	return DefaultChunkSize
}

func (o TransferOptions) EffectiveChunkTimeoutMS() uint32 {
	if o.ChunkTimeoutMS >= MinChunkTimeoutMS && o.ChunkTimeoutMS <= MaxChunkTimeoutMS {
		return uint32(o.ChunkTimeoutMS)
	}
	return DefaultChunkTimeoutMS
}

func (o TransferOptions) EffectiveSeparateHashThresholdBytes() int64 {
	if o.SeparateHashThresholdBytes > 0 {
		return o.SeparateHashThresholdBytes
	}
	return largeTransferSeparateHashThreshold
}

func (o TransferOptions) EffectiveAdaptiveDowngrade() bool {
	return o.AdaptiveChunkDowngrade == nil || *o.AdaptiveChunkDowngrade
}

func (o TransferOptions) EffectivePinUploadEndpoint() bool {
	return o.PinUploadEndpoint == nil || *o.PinUploadEndpoint
}

func (o TransferOptions) EffectiveNodeAffinityRetries() int {
	if o.NodeAffinityRetries == nil {
		return DefaultNodeAffinityRetry
	}
	return max(*o.NodeAffinityRetries, 0)
}

func (o TransferOptions) EffectiveRetryJitter() bool {
	return o.ChunkRetryJitter == nil || *o.ChunkRetryJitter
}

func (o TransferOptions) EffectiveRetryBackoffMax() time.Duration {
	if o.ChunkRetryMaxBackoff > 0 {
		return o.ChunkRetryMaxBackoff
	}
	return maxChunkRetryBackoff
}

type TransferProgress struct {
	TransferredBytes int64
	TotalBytes       int64
	CompletedChunks  int
	TotalChunks      int
	RetryCount       int
	ResumedFromBytes int64
}

func ParseChecksumAlgorithm(raw string, verify *bool) (ChecksumAlgorithm, error) {
	if verify != nil && !*verify {
		return ChecksumNone, nil
	}
	clean := strings.ToLower(strings.TrimSpace(raw))
	switch clean {
	case "":
		return ChecksumSHA256, nil
	case string(ChecksumNone):
		if verify != nil && *verify {
			return "", &Error{Code: "invalid_argument", Message: "checksum_algorithm cannot be none when verify_checksum is true"}
		}
		return ChecksumNone, nil
	case string(ChecksumMD5):
		return ChecksumMD5, nil
	case string(ChecksumSHA256):
		return ChecksumSHA256, nil
	default:
		return "", &Error{Code: "invalid_argument", Message: fmt.Sprintf("unsupported checksum_algorithm %q (expected sha256, md5, or none)", raw)}
	}
}

func ValidateTransferOptions(opts TransferOptions) error {
	if opts.RandomChunkSize {
		if opts.MinChunkSizeBytes < MinChunkSize || opts.MinChunkSizeBytes > MaxChunkSize {
			return &Error{
				Code:    "invalid_argument",
				Message: fmt.Sprintf("min_chunk_size must be between %d and %d bytes", MinChunkSize, MaxChunkSize),
			}
		}
		if opts.MaxChunkSizeBytes < MinChunkSize || opts.MaxChunkSizeBytes > MaxChunkSize {
			return &Error{
				Code:    "invalid_argument",
				Message: fmt.Sprintf("max_chunk_size must be between %d and %d bytes", MinChunkSize, MaxChunkSize),
			}
		}
		if opts.MinChunkSizeBytes > opts.MaxChunkSizeBytes {
			return &Error{
				Code:    "invalid_argument",
				Message: "min_chunk_size must not exceed max_chunk_size",
			}
		}
	} else if opts.ChunkSize < MinChunkSize || opts.ChunkSize > MaxChunkSize {
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("chunk_size must be between %d and %d bytes", MinChunkSize, MaxChunkSize),
		}
	}
	if opts.DelayEnabled {
		if opts.MinDelayMS < 0 || opts.MinDelayMS > MaxDelayMS || opts.MaxDelayMS < 0 || opts.MaxDelayMS > MaxDelayMS {
			return &Error{
				Code:    "invalid_argument",
				Message: fmt.Sprintf("delay must be between 0 and %d ms", MaxDelayMS),
			}
		}
		if opts.MinDelayMS > opts.MaxDelayMS {
			return &Error{
				Code:    "invalid_argument",
				Message: "min_delay_ms must not exceed max_delay_ms",
			}
		}
	}
	switch opts.TransportMode {
	case "", TransportModeAutoStream, TransportModeForceUnary:
	default:
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("unsupported transport_mode %q", opts.TransportMode),
		}
	}
	if opts.MaxRateKiBps < 0 || opts.MaxRateKiBps > MaxRateKiBpsLimit {
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("max_rate_kibps must be between 0 and %d", MaxRateKiBpsLimit),
		}
	}
	if opts.ChunkMaxRetries < MinChunkMaxRetries || opts.ChunkMaxRetries > MaxChunkMaxRetries {
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("chunk_max_retries must be between %d and %d", MinChunkMaxRetries, MaxChunkMaxRetries),
		}
	}
	if opts.ChunkTimeoutMS != 0 && (opts.ChunkTimeoutMS < MinChunkTimeoutMS || opts.ChunkTimeoutMS > MaxChunkTimeoutMS) {
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("chunk_timeout_ms must be between %d and %d", MinChunkTimeoutMS, MaxChunkTimeoutMS),
		}
	}
	if opts.ChunkRetryBackoff != 0 && (opts.ChunkRetryBackoff < 0 || opts.ChunkRetryBackoff > MaxRetryBackoffBaseMS*time.Millisecond) {
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("retry_backoff_base_ms must be between 0 and %d", MaxRetryBackoffBaseMS),
		}
	}
	if opts.ChunkRetryMaxBackoff != 0 && (opts.ChunkRetryMaxBackoff < 0 || opts.ChunkRetryMaxBackoff > MaxRetryBackoffMaxMS*time.Millisecond) {
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("retry_backoff_max_ms must be between 0 and %d", MaxRetryBackoffMaxMS),
		}
	}
	if opts.ChunkRetryBackoff > 0 && opts.ChunkRetryMaxBackoff > 0 && opts.ChunkRetryBackoff > opts.ChunkRetryMaxBackoff {
		return &Error{
			Code:    "invalid_argument",
			Message: "retry_backoff_base_ms must not exceed retry_backoff_max_ms",
		}
	}
	if opts.SeparateHashThresholdBytes != 0 && (opts.SeparateHashThresholdBytes < MinSeparateHashMiB<<20 || opts.SeparateHashThresholdBytes > MaxSeparateHashMiB<<20) {
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("separate_hash_threshold_mib must be between %d and %d", MinSeparateHashMiB, MaxSeparateHashMiB),
		}
	}
	if opts.NodeAffinityRetries != nil && (*opts.NodeAffinityRetries < 0 || *opts.NodeAffinityRetries > MaxNodeAffinityRetry) {
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("node_affinity_retries must be between 0 and %d", MaxNodeAffinityRetry),
		}
	}
	switch opts.RemoteStagingMode {
	case "", StagingSystemTmp, StagingTargetDir, StagingInPlace:
	case StagingCustomDir:
		dir := strings.TrimSpace(opts.RemoteTempDir)
		if dir == "" {
			return &Error{Code: "invalid_argument", Message: "remote_temp_dir is required when remote_staging_mode is custom_dir"}
		}
		for _, r := range dir {
			if r < 0x20 || r == 0x7f {
				return &Error{Code: "invalid_argument", Message: "remote_temp_dir must not contain control characters"}
			}
		}
		if HasTraversalSegment(dir) {
			return &Error{Code: "invalid_argument", Message: "remote_temp_dir must not contain path traversal segments (..)"}
		}
	default:
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("unsupported remote_staging_mode %q", opts.RemoteStagingMode),
		}
	}
	if opts.DirectTransferThresholdBytes < 0 || opts.DirectTransferThresholdBytes > MaxWriteBytes {
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("direct_transfer_threshold_kib must be between 0 and %d KiB", MaxWriteBytes/1024),
		}
	}
	switch opts.ChecksumAlgorithm {
	case ChecksumNone, ChecksumMD5, ChecksumSHA256:
		return nil
	default:
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("unsupported checksum_algorithm %q", opts.ChecksumAlgorithm),
		}
	}
}

func calcTotalChunks(totalBytes int64, chunkSize int) int {
	if chunkSize <= 0 {
		return 0
	}
	if totalBytes <= 0 {
		return 1
	}
	return int((totalBytes + int64(chunkSize) - 1) / int64(chunkSize))
}

// Error represents a standardized fs.manager plugin or boundary error.
type Error struct {
	Code    string `json:"error_code"`
	Message string `json:"error_message"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	return e.Code
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

type Entry struct {
	Name          string `json:"name"`
	Path          string `json:"path"`
	Type          string `json:"type"` // dir | file | symlink | other
	Size          int64  `json:"size"`
	Mtime         int64  `json:"mtime"`
	Readable      bool   `json:"readable"`
	Writable      bool   `json:"writable"`
	Executable    *bool  `json:"executable,omitempty"`
	Mode          *int   `json:"mode,omitempty"`
	Atime         *int64 `json:"atime,omitempty"`
	SymlinkTarget string `json:"symlink_target,omitempty"`
}

type ListRequest struct {
	Path         string   `json:"path"`
	Page         int      `json:"page"`
	PageSize     int      `json:"page_size"`
	Sort         string   `json:"sort"`  // name | mtime | size
	Order        string   `json:"order"` // asc | desc
	ForcePlugin  bool     `json:"include_attributes,omitempty"`
	AllowedRoots []string `json:"-"`
}

type ListResponse struct {
	ResolvedPath string  `json:"resolved_path"`
	ParentPath   string  `json:"parent_path"`
	Total        int     `json:"total"`
	Page         int     `json:"page"`
	PageSize     int     `json:"page_size"`
	HasMore      bool    `json:"has_more"`
	Entries      []Entry `json:"entries"`
}

type ReadRequest struct {
	Path              string   `json:"path"`
	Mode              string   `json:"mode"` // bytes | lines
	Offset            int64    `json:"offset"`
	StartLine         int      `json:"start_line"`
	Limit             int      `json:"limit"`
	MaxBinaryHexBytes int      `json:"-"`
	AllowedRoots      []string `json:"-"`
}

type ReadResponse struct {
	ResolvedPath string `json:"resolved_path"`
	FileSize     int64  `json:"file_size"`
	Offset       int64  `json:"offset"`
	NextOffset   int64  `json:"next_offset"`
	EOF          bool   `json:"eof"`
	IsBinary     bool   `json:"is_binary"`
	Encoding     string `json:"encoding"`
	Content      []byte `json:"-"`
	ContentText  string `json:"content_text,omitempty"`
	ContentHex   string `json:"content_hex,omitempty"`
	BytesRead    int    `json:"bytes_read"`
}

type WriteRequest struct {
	Path          string   `json:"path"`
	Content       []byte   `json:"-"`
	CreateParents bool     `json:"create_parents"`
	Overwrite     bool     `json:"overwrite"`
	AllowedRoots  []string `json:"-"`
}

type WriteResponse struct {
	ResolvedPath string `json:"resolved_path"`
	BytesWritten int64  `json:"bytes_written"`
	Mtime        int64  `json:"mtime"`
}

type UploadResponse struct {
	ResolvedPath           string            `json:"resolved_path"`
	ReceivedBytes          int64             `json:"received_bytes"`
	SHA256                 string            `json:"sha256,omitempty"`
	MD5                    string            `json:"md5,omitempty"`
	ChecksumAlgorithm      ChecksumAlgorithm `json:"checksum_algorithm"`
	Checksum               string            `json:"checksum,omitempty"`
	ChecksumVerified       bool              `json:"checksum_verified"`
	Chunks                 int               `json:"chunks"`
	ResumedFromBytes       int64             `json:"resumed_from_bytes,omitempty"`
	ChunkRetries           int               `json:"chunk_retries,omitempty"`
	NodeAffinityMismatches int               `json:"node_affinity_mismatches,omitempty"`
	EffectiveChunkSize     int               `json:"effective_chunk_size,omitempty"`
}

type DownloadResponse struct {
	ResolvedPath       string            `json:"resolved_path"`
	LocalPath          string            `json:"local_path"`
	FileSize           int64             `json:"file_size"`
	Mtime              int64             `json:"mtime"`
	SHA256             string            `json:"sha256,omitempty"`
	MD5                string            `json:"md5,omitempty"`
	ChecksumAlgorithm  ChecksumAlgorithm `json:"checksum_algorithm"`
	Checksum           string            `json:"checksum,omitempty"`
	ChecksumVerified   bool              `json:"checksum_verified"`
	Chunks             int               `json:"chunks"`
	ResumedFromBytes   int64             `json:"resumed_from_bytes,omitempty"`
	ChunkRetries       int               `json:"chunk_retries,omitempty"`
	EffectiveChunkSize int               `json:"effective_chunk_size,omitempty"`
}

type HashResponse struct {
	ResolvedPath      string            `json:"resolved_path"`
	FileSize          int64             `json:"file_size"`
	Mtime             int64             `json:"mtime"`
	ChecksumAlgorithm ChecksumAlgorithm `json:"checksum_algorithm"`
	Checksum          string            `json:"checksum"`
	SHA256            string            `json:"sha256,omitempty"`
	MD5               string            `json:"md5,omitempty"`
}

type DeleteRequest struct {
	Path         string   `json:"path"`
	Recursive    bool     `json:"recursive"`
	AllowedRoots []string `json:"-"`
}

type DeleteResponse struct {
	ResolvedPath string `json:"resolved_path"`
	DeletedCount int    `json:"deleted_count"`
}

type MkdirRequest struct {
	Path          string   `json:"path"`
	CreateParents bool     `json:"create_parents"`
	AllowedRoots  []string `json:"-"`
}

type MkdirResponse struct {
	ResolvedPath string `json:"resolved_path"`
}

type RenameRequest struct {
	Path         string   `json:"path"`
	NewPath      string   `json:"new_path"`
	Overwrite    bool     `json:"overwrite"`
	AllowedRoots []string `json:"-"`
}

type RenameResponse struct {
	ResolvedPath string `json:"resolved_path"`
}

type CopyRequest struct {
	Path          string   `json:"path"`
	NewPath       string   `json:"new_path"`
	Overwrite     bool     `json:"overwrite"`
	Recursive     *bool    `json:"recursive,omitempty"`
	CreateParents bool     `json:"create_parents,omitempty"`
	AllowedRoots  []string `json:"-"`
}

type CopyResponse struct {
	ResolvedPath string `json:"resolved_path"`
	CopiedFiles  int    `json:"copied_files"`
	CopiedDirs   int    `json:"copied_dirs"`
	BytesCopied  int64  `json:"bytes_copied"`
}

// SetAttributesRequest edits permission bits and/or timestamps of a remote path.
// Nil fields are left untouched.
type SetAttributesRequest struct {
	Path         string   `json:"path"`
	Mode         *int     `json:"mode,omitempty"`
	Mtime        *int64   `json:"mtime,omitempty"`
	Atime        *int64   `json:"atime,omitempty"`
	AllowedRoots []string `json:"-"`
}

// SetAttributesResponse reports the post-change metadata returned by the plugin.
type SetAttributesResponse struct {
	ResolvedPath string `json:"resolved_path"`
	Mode         int    `json:"mode"`
	Mtime        int64  `json:"mtime"`
	Atime        int64  `json:"atime"`
}

// ArtifactResolver resolves the target-optimal fs.manager plugin artifact lazily once local boundary checks pass.

const MaxPermissionBits = 0o7777

// MaxUnixTimestampSeconds bounds editable timestamps to 9999-12-31T23:59:59Z so
// invalid millisecond/microsecond timestamps cannot overflow plugin runtimes.
const MaxUnixTimestampSeconds int64 = 253402300799

// ValidateSetAttributesRequest checks range and presence constraints before any
// remote call. Boundary checks for Path remain in SetAttributesContext.
func ValidateSetAttributesRequest(req SetAttributesRequest) error {
	if strings.TrimSpace(req.Path) == "" {
		return &Error{Code: "invalid_argument", Message: "path is required"}
	}
	if req.Mode == nil && req.Mtime == nil && req.Atime == nil {
		return &Error{Code: "invalid_argument", Message: "at least one of mode, mtime, or atime is required"}
	}
	if req.Mode != nil && (*req.Mode < 0 || *req.Mode > MaxPermissionBits) {
		return &Error{Code: "invalid_argument", Message: fmt.Sprintf("mode must be between 0 and %d", MaxPermissionBits)}
	}
	if req.Mtime != nil && (*req.Mtime < 0 || *req.Mtime > MaxUnixTimestampSeconds) {
		return &Error{Code: "invalid_argument", Message: "mtime is out of range"}
	}
	if req.Atime != nil && (*req.Atime < 0 || *req.Atime > MaxUnixTimestampSeconds) {
		return &Error{Code: "invalid_argument", Message: "atime is out of range"}
	}
	return nil
}
