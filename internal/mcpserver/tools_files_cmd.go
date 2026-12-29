package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/fsmanager"
	"noone/internal/linuxaudit"
	"noone/internal/store"
)

type fileListArgs struct {
	SiteID   string `json:"site_id" jsonschema:"Target site ID (requires per-site file:read authorization)"`
	Path     string `json:"path,omitempty" jsonschema:"Remote directory path"`
	Page     int    `json:"page,omitempty" jsonschema:"Page number (default 1)"`
	PageSize int    `json:"page_size,omitempty" jsonschema:"Entries per page (default 100, max 500)"`
	Sort     string `json:"sort,omitempty" jsonschema:"Sort field: name, mtime, or size"`
	Order    string `json:"order,omitempty" jsonschema:"Sort order: asc or desc"`
}

type fileReadArgs struct {
	SiteID    string `json:"site_id" jsonschema:"Target site ID (requires per-site file:read authorization)"`
	Path      string `json:"path" jsonschema:"Remote file path"`
	Mode      string `json:"mode,omitempty" jsonschema:"bytes (default) or lines"`
	Offset    int64  `json:"offset,omitempty" jsonschema:"Byte offset (for bytes mode)"`
	StartLine int    `json:"start_line,omitempty" jsonschema:"1-indexed start line (for lines mode)"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Max bytes (<=524288) or max lines (<=1000)"`
}

type fileDownloadArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target site ID (requires per-site file:read authorization)"`
	Path   string `json:"path" jsonschema:"Remote file path to download"`
	SaveAs string `json:"save_as,omitempty" jsonschema:"Relative filename inside this site's workspace downloads directory"`
}

type fileWriteArgs struct {
	SiteID        string `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	Path          string `json:"path" jsonschema:"Remote file path"`
	Content       string `json:"content" jsonschema:"UTF-8 text content (max 512 KiB)"`
	CreateParents bool   `json:"create_parents,omitempty" jsonschema:"Create missing parent directories"`
	Overwrite     *bool  `json:"overwrite,omitempty" jsonschema:"Overwrite existing file (default true)"`
}

type fileUploadArgs struct {
	SiteID        string `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	Path          string `json:"path" jsonschema:"Remote destination file path"`
	ContentBase64 string `json:"content_base64,omitempty" jsonschema:"Base64-encoded file bytes (max 2 MiB decoded; mutually exclusive with local_path)"`
	LocalPath     string `json:"local_path,omitempty" jsonschema:"Local file path inside this site's workspace downloads directory (mutually exclusive with content_base64)"`
	CreateParents bool   `json:"create_parents,omitempty" jsonschema:"Create missing parent directories"`
	Overwrite     *bool  `json:"overwrite,omitempty" jsonschema:"Overwrite existing remote file (default true)"`
}

// Fits below the 4 MiB MCP JSON-RPC HTTP body limit after Base64 expansion (~2.67 MiB).
const maxMCPInlineUploadBytes = 2 << 20

type fileDeleteArgs struct {
	SiteID    string `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	Path      string `json:"path" jsonschema:"Remote file or directory path"`
	Recursive bool   `json:"recursive,omitempty" jsonschema:"Recursively delete directory (default false)"`
}

type fileArchiveArgs struct {
	SiteID      string   `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	Paths       []string `json:"paths" jsonschema:"One or more remote file or directory paths to include in the archive"`
	Output      string   `json:"output" jsonschema:"Destination remote .zip archive file path"`
	Format      string   `json:"format,omitempty" jsonschema:"Archive format (default zip)"`
	Level       *int     `json:"level,omitempty" jsonschema:"Compression level from 0 (store) to 9 (best compression), default 6"`
	Password    string   `json:"password,omitempty" jsonschema:"Optional password for traditional PKZIP (ZipCrypto) encryption"`
	Overwrite   bool     `json:"overwrite,omitempty" jsonschema:"If true, overwrite an existing archive at output (default false)"`
	IncludeRoot *bool    `json:"include_root,omitempty" jsonschema:"If true (default), preserve top-level directory names inside the archive"`
}

type fileCopyArgs struct {
	SiteID        string `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	Path          string `json:"path" jsonschema:"Source remote file or directory path"`
	NewPath       string `json:"new_path" jsonschema:"Destination remote file or directory path"`
	Overwrite     bool   `json:"overwrite,omitempty" jsonschema:"If true, overwrite existing destination files (default false)"`
	Recursive     *bool  `json:"recursive,omitempty" jsonschema:"If true (default), recursively copy directories"`
	CreateParents bool   `json:"create_parents,omitempty" jsonschema:"Create missing destination parent directories (default false)"`
}

type fileArchiveListArgs struct {
	SiteID   string `json:"site_id" jsonschema:"Target site ID (requires per-site file:read authorization)"`
	Archive  string `json:"archive" jsonschema:"Remote .zip archive file path"`
	Format   string `json:"format,omitempty" jsonschema:"Archive format (default zip)"`
	Page     int    `json:"page,omitempty" jsonschema:"Page number (default 1)"`
	PageSize int    `json:"page_size,omitempty" jsonschema:"Entries per page (default 200, max 1000)"`
	Filter   string `json:"filter,omitempty" jsonschema:"Optional case-insensitive entry name substring filter"`
	Password string `json:"password,omitempty" jsonschema:"Optional archive password when inspecting an encrypted ZIP"`
}

type fileArchiveExtractArgs struct {
	SiteID        string `json:"site_id" jsonschema:"Target site ID (requires per-site file:write authorization)"`
	Archive       string `json:"archive" jsonschema:"Remote .zip archive file path"`
	Output        string `json:"output" jsonschema:"Destination directory for safe extraction"`
	Format        string `json:"format,omitempty" jsonschema:"Archive format (default zip)"`
	Overwrite     bool   `json:"overwrite,omitempty" jsonschema:"If true, overwrite existing destination files (default false)"`
	MaxFiles      *int   `json:"max_files,omitempty" jsonschema:"Optional cap on extracted file/symlink entries (default 200000)"`
	MaxTotalBytes *int64 `json:"max_total_bytes,omitempty" jsonschema:"Optional cap on total extracted bytes (default 536870912)"`
	Password      string `json:"password,omitempty" jsonschema:"Optional password for traditional PKZIP (ZipCrypto) encrypted entries"`
}

type execCommandArgs struct {
	SiteID          string `json:"site_id" jsonschema:"Target site ID (requires per-site cmd:exec authorization)"`
	Cmd             string `json:"cmd" jsonschema:"Command string to execute on the remote host"`
	Cwd             string `json:"cwd,omitempty" jsonschema:"Optional working directory path"`
	Shell           string `json:"shell,omitempty" jsonschema:"Optional shell mode: auto (default), sh, bash, cmd, or powershell"`
	ShellPath       string `json:"shell_path,omitempty" jsonschema:"Optional absolute POSIX shell executable path (for example /bin/sh or /bin/bash); takes precedence over shell"`
	CommandTemplate string `json:"command_template,omitempty" jsonschema:"Optional command wrapper template; use {{command}} as the placeholder for the operator command"`
	Encoding        string `json:"encoding,omitempty" jsonschema:"Optional output character encoding: auto (default, auto-detects UTF-8/GBK/GB18030/Big5/Shift_JIS/EUC-KR/UTF-16/Windows-1252), utf-8, gbk, gb18030, big5, shift_jis, euc-kr, utf-16le, utf-16be, or windows-1252"`
	Identity        string `json:"identity,omitempty" jsonschema:"Optional execution identity: original (default) or elevated"`
	Backend         string `json:"backend,omitempty" jsonschema:"Optional Java execution backend: auto (default), runtime, process_builder, jni, ffm, or jna"`
	TimeoutMS       int    `json:"timeout_ms,omitempty" jsonschema:"Optional command timeout in milliseconds (default 10000, max 25000)"`
}

type linuxPrivAuditArgs struct {
	SiteID      string   `json:"site_id" jsonschema:"Target Linux Java site ID (requires per-site priv:read authorization)"`
	Action      string   `json:"action,omitempty" jsonschema:"Audit action: all (default), capabilities, mounts, suid_sudo, k8s_rbac, or cloud_imds"`
	Checks      []string `json:"checks,omitempty" jsonschema:"Optional explicit check IDs to execute when action=all"`
	TimeoutMS   int      `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (1000-25000, default 8000)"`
	ProbeK8sAPI *bool    `json:"probe_k8s_api,omitempty" jsonschema:"Whether to actively probe the Kubernetes API server during k8s_rbac check (default true)"`
	ProbeIMDS   *bool    `json:"probe_imds,omitempty" jsonschema:"Whether to actively probe cloud instance metadata endpoints during cloud_imds check (default true)"`
	IMDSURL     string   `json:"imds_url,omitempty" jsonschema:"Optional custom cloud IMDS base URL override for cloud_imds probing"`
	K8sAPIURL   string   `json:"k8s_api_url,omitempty" jsonschema:"Optional custom Kubernetes API base URL override for k8s_rbac probing"`
}

func (s *Server) fileReadTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"file_list",
			"List directory entries on a website (fs.manager plugin; denied by default unless file:read is authorized for this site in NoOne Desktop).",
			"file_read",
			app.ScopeFileRead,
			[]string{"file.list", "mcp.file_list"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileListArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_list", args.SiteID, args.Path, app.ScopeFileRead)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FileList(ctx, actor, args.SiteID, fsmanager.ListRequest{
					Path:         args.Path,
					Page:         args.Page,
					PageSize:     args.PageSize,
					Sort:         args.Sort,
					Order:        args.Order,
					AllowedRoots: roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"file_read",
			"Read a remote file with byte or line pagination (fs.manager plugin; denied by default unless file:read is authorized for this site in NoOne Desktop).",
			"file_read",
			app.ScopeFileRead,
			[]string{"file.read", "mcp.file_read"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileReadArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_read", args.SiteID, args.Path, app.ScopeFileRead)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FileRead(ctx, actor, args.SiteID, fsmanager.ReadRequest{
					Path:         args.Path,
					Mode:         args.Mode,
					Offset:       args.Offset,
					StartLine:    args.StartLine,
					Limit:        args.Limit,
					AllowedRoots: roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"file_download",
			"Download a remote file via chunked transfer into this site's workspace downloads directory (fs.manager plugin; denied by default unless file:read is authorized for this site in NoOne Desktop).",
			"file_read",
			app.ScopeFileRead,
			[]string{"file.download", "mcp.file_download"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileDownloadArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_download", args.SiteID, args.Path, app.ScopeFileRead)
				if denied != nil {
					return denied, nil, nil
				}
				saveAs := strings.TrimSpace(args.SaveAs)
				if saveAs == "" {
					saveAs = fsmanager.RemoteBaseName(args.Path)
				}
				siteDownloadsDir := filepath.Join(s.app.DownloadsDir(), "mcp", filepath.Base(args.SiteID))
				opts := fsmanager.TransferOptions{
					ChunkSize:         fsmanager.DefaultChunkSize,
					ChunkMaxRetries:   fsmanager.DefaultChunkMaxRetries,
					ChunkRetryBackoff: fsmanager.DefaultChunkRetryBackoff,
					ChecksumAlgorithm: fsmanager.ChecksumSHA256,
				}
				s.app.ApplySiteTransferPreferencesToOptions(ctx, args.SiteID, &opts)
				resp, err := s.app.FileDownloadToDirWithOptions(ctx, actor, args.SiteID, args.Path, siteDownloadsDir, saveAs, opts, roots)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"file_archive_list",
			"Inspect entries inside a remote ZIP archive with pre-extraction security checks (absolute paths, traversal, symlink escapes, control characters, and case conflicts) within authorized roots (archive.pack plugin; denied by default unless file:read is authorized for this site in NoOne Desktop).",
			"file_read",
			app.ScopeFileRead,
			[]string{"file.archive.list", "mcp.file_archive_list"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileArchiveListArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_archive_list", args.SiteID, args.Archive, app.ScopeFileRead)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FileListArchive(ctx, actor, args.SiteID, app.FileListArchiveRequest{
					Archive:      args.Archive,
					Format:       args.Format,
					Page:         args.Page,
					PageSize:     args.PageSize,
					Filter:       args.Filter,
					Password:     args.Password,
					AllowedRoots: roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
	}
}

func (s *Server) fileWriteTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"file_write",
			"Write UTF-8 text content (<= 512 KiB) to a remote file within authorized roots (fs.manager plugin; denied by default unless file:write is authorized for this site in NoOne Desktop).",
			"file_write",
			app.ScopeFileWrite,
			[]string{"file.write", "mcp.file_write"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileWriteArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_write", args.SiteID, args.Path, app.ScopeFileWrite)
				if denied != nil {
					return denied, nil, nil
				}
				overwrite := true
				if args.Overwrite != nil {
					overwrite = *args.Overwrite
				}
				resp, err := s.app.FileWrite(ctx, actor, args.SiteID, fsmanager.WriteRequest{
					Path:          args.Path,
					Content:       []byte(args.Content),
					CreateParents: args.CreateParents,
					Overwrite:     overwrite,
					AllowedRoots:  roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"file_upload",
			"Upload file bytes (base64 or site-scoped workspace local file) via chunked transfer with SHA-256 verification (fs.manager plugin; denied by default unless file:write is authorized for this site in NoOne Desktop).",
			"file_write",
			app.ScopeFileWrite,
			[]string{"file.upload", "mcp.file_upload"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileUploadArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_upload", args.SiteID, args.Path, app.ScopeFileWrite)
				if denied != nil {
					return denied, nil, nil
				}
				hasLocal := strings.TrimSpace(args.LocalPath) != ""
				hasBase64 := args.ContentBase64 != ""
				if !hasLocal && !hasBase64 {
					return errToolResult(fmt.Errorf("%w: either content_base64 or local_path is required", app.ErrInvalidInput)), nil, nil
				}
				if hasLocal && hasBase64 {
					return errToolResult(fmt.Errorf("%w: specify either content_base64 or local_path, not both", app.ErrInvalidInput)), nil, nil
				}
				overwrite := true
				if args.Overwrite != nil {
					overwrite = *args.Overwrite
				}
				opts := fsmanager.TransferOptions{
					ChunkSize:         fsmanager.DefaultChunkSize,
					ChunkMaxRetries:   fsmanager.DefaultChunkMaxRetries,
					ChunkRetryBackoff: fsmanager.DefaultChunkRetryBackoff,
					ChecksumAlgorithm: fsmanager.ChecksumSHA256,
				}
				s.app.ApplySiteTransferPreferencesToOptions(ctx, args.SiteID, &opts)
				opts.Overwrite = &overwrite
				if hasLocal {
					siteDownloadsDir := filepath.Join(s.app.DownloadsDir(), "mcp", filepath.Base(args.SiteID))
					safeLocal, err := fsmanager.EnsureWithinLocalDir(siteDownloadsDir, args.LocalPath)
					if err != nil {
						scopes, effectiveRoots, expiresAt, expired := s.app.EffectiveSitePluginPermission(ctx, args.SiteID)
						authScope := &store.ActivityAuthScope{
							RequiredScope: app.ScopeFileWrite,
							Scopes:        scopes,
							AllowedRoots:  effectiveRoots,
							Expired:       expired,
						}
						if expiresAt != nil {
							authScope.ExpiresAt = *expiresAt
						}
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.file_upload", args.SiteID, args.Path, "permission_denied", &store.ActivityDetails{
							Summary: "Local upload source outside site downloads directory",
							Params: map[string]any{
								"tool":           "file_upload",
								"requested_path": args.Path,
								"local_path":     filepath.Base(args.LocalPath),
								"create_parents": args.CreateParents,
								"overwrite":      overwrite,
							},
							TargetPath: args.Path,
							AuthScope:  authScope,
							Result: map[string]any{
								"error_code":    "permission_denied",
								"error_message": err.Error(),
							},
							HighRisk: true,
						})
						return errToolResult(err), nil, nil
					}
					if !overwrite {
						exists, existsErr := s.app.FilePathExistsWithRoots(ctx, args.SiteID, args.Path, roots)
						if existsErr != nil {
							return errToolResult(existsErr), nil, nil
						}
						if exists {
							return errToolResult(&fsmanager.Error{Code: "already_exists", Message: "file already exists: " + args.Path}), nil, nil
						}
					}
					resp, err := s.app.FileUploadLocalWithOptions(ctx, actor, args.SiteID, args.Path, safeLocal, args.CreateParents, opts, roots)
					if err != nil {
						return errToolResult(err), nil, nil
					}
					return okToolResult(resp)
				}
				if base64.StdEncoding.DecodedLen(len(args.ContentBase64)) > maxMCPInlineUploadBytes {
					return errToolResult(&fsmanager.Error{Code: "payload_too_large", Message: "content_base64 exceeds 2 MiB limit; stage file locally and use local_path"}), nil, nil
				}
				raw, err := base64.StdEncoding.DecodeString(args.ContentBase64)
				if err != nil {
					return errToolResult(fmt.Errorf("invalid content_base64: %w", err)), nil, nil
				}
				if len(raw) > maxMCPInlineUploadBytes {
					return errToolResult(&fsmanager.Error{Code: "payload_too_large", Message: "content_base64 exceeds 2 MiB limit; stage file locally and use local_path"}), nil, nil
				}
				if !overwrite {
					exists, existsErr := s.app.FilePathExistsWithRoots(ctx, args.SiteID, args.Path, roots)
					if existsErr != nil {
						return errToolResult(existsErr), nil, nil
					}
					if exists {
						return errToolResult(&fsmanager.Error{Code: "already_exists", Message: "file already exists: " + args.Path}), nil, nil
					}
				}
				resp, err := s.app.FileUploadReaderWithOptions(ctx, actor, args.SiteID, args.Path, bytes.NewReader(raw), int64(len(raw)), args.CreateParents, opts, roots)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"file_delete",
			"Delete a remote file or directory (default recursive=false) within authorized roots (fs.manager plugin; denied by default unless file:write is authorized for this site in NoOne Desktop).",
			"file_write",
			app.ScopeFileWrite,
			[]string{"file.delete", "mcp.file_delete"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileDeleteArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_delete", args.SiteID, args.Path, app.ScopeFileWrite)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FileDelete(ctx, actor, args.SiteID, fsmanager.DeleteRequest{
					Path:         args.Path,
					Recursive:    args.Recursive,
					AllowedRoots: roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"file_archive",
			"Compress one or more remote files or directories into a ZIP archive within authorized roots, with optional compression level and ZipCrypto password encryption (archive.pack plugin; denied by default unless file:write is authorized for this site in NoOne Desktop).",
			"file_write",
			app.ScopeFileWrite,
			[]string{"file.archive", "mcp.file_archive"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileArchiveArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_archive", args.SiteID, args.Output, app.ScopeFileWrite)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FilePackArchive(ctx, actor, args.SiteID, app.FileArchiveRequest{
					Paths:        args.Paths,
					Output:       args.Output,
					Format:       args.Format,
					Level:        args.Level,
					Password:     args.Password,
					Overwrite:    args.Overwrite,
					IncludeRoot:  args.IncludeRoot,
					AllowedRoots: roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"file_copy",
			"Copy a remote file or directory to another path within authorized roots (fs.manager plugin; denied by default unless file:write is authorized for this site in NoOne Desktop).",
			"file_write",
			app.ScopeFileWrite,
			[]string{"file.copy", "mcp.file_copy"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileCopyArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_copy", args.SiteID, args.NewPath, app.ScopeFileWrite)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FileCopy(ctx, actor, args.SiteID, fsmanager.CopyRequest{
					Path:          args.Path,
					NewPath:       args.NewPath,
					Overwrite:     args.Overwrite,
					Recursive:     args.Recursive,
					CreateParents: args.CreateParents,
					AllowedRoots:  roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"file_archive_extract",
			"Safely extract a remote ZIP archive into a target directory within authorized roots after validating against absolute paths, '..' traversal, symlink escapes, control characters, and case conflicts; pass password for ZipCrypto-encrypted entries (archive.pack plugin; denied by default unless file:write is authorized for this site in NoOne Desktop).",
			"file_write",
			app.ScopeFileWrite,
			[]string{"file.archive.extract", "mcp.file_archive_extract"},
			func(ctx context.Context, req *mcp.CallToolRequest, args fileArchiveExtractArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				roots, denied := s.authorizePluginTool(ctx, actor, "file_archive_extract", args.SiteID, args.Output, app.ScopeFileWrite)
				if denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.FileExtractArchive(ctx, actor, args.SiteID, app.FileExtractArchiveRequest{
					Archive:       args.Archive,
					Output:        args.Output,
					Format:        args.Format,
					Overwrite:     args.Overwrite,
					MaxFiles:      args.MaxFiles,
					MaxTotalBytes: args.MaxTotalBytes,
					Password:      args.Password,
					AllowedRoots:  roots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
	}
}

func (s *Server) cmdExecTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"exec_command",
			"Execute a shell command on a website host (cmd.exec plugin; denied by default unless cmd:exec is authorized for this site in NoOne Desktop).",
			"cmd_exec",
			app.ScopeCmdExec,
			[]string{"cmd.exec", "mcp.exec_command"},
			func(ctx context.Context, req *mcp.CallToolRequest, args execCommandArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "exec_command", args.SiteID, args.Cwd, app.ScopeCmdExec); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ExecCommand(ctx, actor, args.SiteID, cmdexec.ExecRequest{
					Cmd:             args.Cmd,
					Cwd:             args.Cwd,
					Shell:           args.Shell,
					ShellPath:       args.ShellPath,
					CommandTemplate: args.CommandTemplate,
					Encoding:        args.Encoding,
					Identity:        args.Identity,
					Backend:         args.Backend,
					TimeoutMS:       args.TimeoutMS,
					EnforceOpsec:    true,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
	}
}

func (s *Server) linuxPrivAuditTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"linux_priv_audit",
			"Run a pure-Java read-only Linux privilege escalation posture audit (SUID/SGID, file/process capabilities, sudo/doas, kernel/ASLR/LSM, container/cgroups, writable paths, cron/systemd units) on a Linux Java site (requires per-site priv:read authorization).",
			"diagnostics",
			app.ScopePrivRead,
			[]string{"linux.priv_audit", "mcp.linux_priv_audit"},
			func(ctx context.Context, req *mcp.CallToolRequest, args linuxPrivAuditArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "linux_priv_audit", args.SiteID, "", app.ScopePrivRead); denied != nil {
					return denied, nil, nil
				}
				report, err := s.app.RunLinuxPrivAudit(ctx, actor, args.SiteID, linuxaudit.AuditRequest{
					Action:      args.Action,
					Checks:      args.Checks,
					TimeoutMS:   args.TimeoutMS,
					ProbeK8sAPI: args.ProbeK8sAPI,
					ProbeIMDS:   args.ProbeIMDS,
					IMDSURL:     args.IMDSURL,
					K8sAPIURL:   args.K8sAPIURL,
				})
				return toolResultOrErr(report, err)
			},
		),
	}
}
