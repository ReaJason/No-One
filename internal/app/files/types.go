package files

import (
	"context"
	"errors"
	"io"
	"maps"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/fsmanager"
	"noone/internal/privilege"
	"noone/internal/store"
)

// Host defines the narrow control-plane dependencies needed by file and command workflows.
type Host interface {
	hostdeps.CoreHost
	hostdeps.ActivityHost
	hostdeps.SessionHost
	RecordFSDirCache(siteID string, resp *fsmanager.ListResponse)
	RecordFSFileCache(siteID string, req fsmanager.ReadRequest, resp *fsmanager.ReadResponse)
	RecordFSFileWriteCache(siteID string, req fsmanager.WriteRequest, resp *fsmanager.WriteResponse)
	ArchivePlanWarnings(paths []string, output string) ([]string, error)
	BuiltinPluginExecDefaultTimeoutMS(pluginID string) uint32
	ValidateTransferCarrierForSite(site *store.Site, direction string, chunkSize int) error
	Privileges() *privilege.Manager
	ReportProgress(ctx context.Context, progress, total float64, message string)
	SHA256Prefix(data []byte, n int) string
	SummarizeText(s string, maxLen int) string
}

// Service implements remote filesystem CRUD, streaming transfer, archive, and command execution.
type Service struct {
	host Host
}

func NewService(host Host) *Service {
	return &Service{host: host}
}

func DecisionForFileErr(err error) string {
	if fe, ok := errors.AsType[*fsmanager.Error](err); ok && (fe.Code == "permission_denied" || fe.Code == "unsafe_archive_entry") {
		return "deny"
	}
	return "allow"
}

func SitePrivilegeConfigChanged(before, after store.Site) bool {
	return !strings.EqualFold(before.Runtime, after.Runtime) ||
		before.Endpoint != after.Endpoint ||
		before.ProxyURL != after.ProxyURL ||
		before.TLSVerify != after.TLSVerify ||
		before.CACertPEM != after.CACertPEM ||
		!strings.EqualFold(before.PSKHex, after.PSKHex) ||
		!maps.Equal(before.CustomHeaders, after.CustomHeaders) ||
		!maps.Equal(before.CustomQueryParams, after.CustomQueryParams) ||
		before.TrafficProfileID != after.TrafficProfileID ||
		before.TrafficProfileHash != after.TrafficProfileHash
}

type FileUploadStreamRequest struct {
	RemotePath    string
	Reader        io.Reader
	TotalSize     int64
	CreateParents bool
	Options       fsmanager.TransferOptions
	AllowedRoots  []string
}

type FileUploadLocalRequest struct {
	RemotePath    string
	LocalPath     string
	CreateParents bool
	Options       fsmanager.TransferOptions
	AllowedRoots  []string
}

type FileDownloadFileRequest struct {
	RemotePath                string
	LocalDest                 string
	Options                   fsmanager.TransferOptions
	AllowedRoots              []string
	EnforceWorkspaceDownloads bool
}

type FileArchiveRequest struct {
	Paths        []string `json:"paths"`
	Output       string   `json:"output"`
	Format       string   `json:"format,omitempty"`
	Level        *int     `json:"level,omitempty"`
	Password     string   `json:"password,omitempty"`
	Overwrite    bool     `json:"overwrite,omitempty"`
	IncludeRoot  *bool    `json:"include_root,omitempty"`
	AllowedRoots []string `json:"-"`
}

type FileArchiveResponse struct {
	Archive     string   `json:"archive"`
	Format      string   `json:"format"`
	Files       int      `json:"files"`
	Directories int      `json:"directories"`
	Skipped     int      `json:"skipped"`
	Size        int64    `json:"size"`
	SHA256      string   `json:"sha256"`
	DurationMS  int64    `json:"duration_ms"`
	Encrypted   bool     `json:"encrypted,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

type ArchiveEntry struct {
	Name           string `json:"name"`
	Type           string `json:"type"`
	Size           int64  `json:"size"`
	CompressedSize int64  `json:"compressed_size"`
	Mtime          int64  `json:"mtime"`
	CRC32          string `json:"crc32"`
	Method         string `json:"method"`
	Mode           int    `json:"mode"`
	SymlinkTarget  string `json:"symlink_target,omitempty"`
	UnsafeReason   string `json:"unsafe_reason,omitempty"`
	Encrypted      bool   `json:"encrypted,omitempty"`
}

type FileListArchiveRequest struct {
	Archive      string   `json:"archive"`
	Format       string   `json:"format,omitempty"`
	Page         int      `json:"page,omitempty"`
	PageSize     int      `json:"page_size,omitempty"`
	Filter       string   `json:"filter,omitempty"`
	Password     string   `json:"password,omitempty"`
	AllowedRoots []string `json:"-"`
}

type FileListArchiveResponse struct {
	Archive                string         `json:"archive"`
	Format                 string         `json:"format"`
	Size                   int64          `json:"size"`
	TotalEntries           int            `json:"total_entries"`
	FilteredEntries        int            `json:"filtered_entries"`
	Files                  int            `json:"files"`
	Directories            int            `json:"directories"`
	Symlinks               int            `json:"symlinks"`
	TotalUncompressedBytes int64          `json:"total_uncompressed_bytes"`
	Safe                   bool           `json:"safe"`
	ViolationCount         int            `json:"violation_count"`
	FirstViolation         string         `json:"first_violation,omitempty"`
	Page                   int            `json:"page"`
	PageSize               int            `json:"page_size"`
	HasMore                bool           `json:"has_more"`
	Entries                []ArchiveEntry `json:"entries"`
}

type FileExtractArchiveRequest struct {
	Archive       string   `json:"archive"`
	Output        string   `json:"output"`
	Format        string   `json:"format,omitempty"`
	Overwrite     bool     `json:"overwrite,omitempty"`
	MaxFiles      *int     `json:"max_files,omitempty"`
	MaxTotalBytes *int64   `json:"max_total_bytes,omitempty"`
	Password      string   `json:"password,omitempty"`
	AllowedRoots  []string `json:"-"`
}

type FileExtractArchiveResponse struct {
	Archive        string `json:"archive"`
	Output         string `json:"output"`
	Format         string `json:"format"`
	Files          int    `json:"files"`
	Directories    int    `json:"directories"`
	Symlinks       int    `json:"symlinks"`
	BytesExtracted int64  `json:"bytes_extracted"`
	DurationMS     int64  `json:"duration_ms"`
}
