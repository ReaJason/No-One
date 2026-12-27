package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/diag"
	"noone/internal/fsmanager"
	"noone/internal/privilege"
	"noone/internal/store"
)

func (s *Service) newFSClient(ctx context.Context, siteID string) (*store.Site, *fsmanager.Client, context.CancelFunc, error) {
	resolved, err := s.resolveActiveSiteAndKeys(ctx, siteID)
	if err != nil {
		return nil, nil, nil, err
	}
	// Bind per-request timeout on transport/chunk rather than clamping an entire multi-chunk transfer to one timeout.
	sess, err := s.acquireSiteSession(resolved, s.fileTimeout)
	if err != nil {
		return nil, nil, nil, err
	}
	site := resolved.Site
	if _, err := assets.ResolveBaselinePluginArtifact(fsmanager.PluginID, site.Runtime); err != nil {
		return nil, nil, nil, err
	}
	keys := resolved.Keys
	resolver := func(callCtx context.Context) ([]byte, string, error) {
		payload, entry, _, _, rerr := s.resolveBuiltinPluginArtifact(callCtx, site, keys, sess, fsmanager.PluginID)
		return payload, entry, rerr
	}
	cleanup := func() {}
	return site, fsmanager.NewLazyClientWithTimeout(sess, resolver, s.fileTimeout), cleanup, nil
}

func decisionForFileErr(err error) string {
	var fe *fsmanager.Error
	if errors.As(err, &fe) && (fe.Code == "permission_denied" || fe.Code == "unsafe_archive_entry") {
		return "deny"
	}
	return "allow"
}

func (s *Service) FileList(ctx context.Context, actor Actor, siteID string, req fsmanager.ListRequest) (*fsmanager.ListResponse, error) {
	reqPath := sanitizePath(req.Path)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileRead, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"page":           req.Page,
		"page_size":      req.PageSize,
	}
	if req.Sort != "" {
		params["sort"] = req.Sort
	}
	if req.Order != "" {
		params["order"] = req.Order
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.list", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to list directory",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.ListContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.list", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to list directory",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.recordFSDirCache(site.ID, resp)
	s.logActivityWithDetails(ctx, actor, "file.list", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Listed directory entries",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"entry_count":   len(resp.Entries),
			"total":         resp.Total,
			"has_more":      resp.HasMore,
		},
	})
	return resp, nil
}

func (s *Service) FileRead(ctx context.Context, actor Actor, siteID string, req fsmanager.ReadRequest) (*fsmanager.ReadResponse, error) {
	reqPath := sanitizePath(req.Path)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileRead, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"mode":           req.Mode,
		"offset":         req.Offset,
		"start_line":     req.StartLine,
		"limit":          req.Limit,
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.read", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to read file",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.ReadContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.read", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to read file",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.recordFSFileCache(site.ID, req, resp)
	s.logActivityWithDetails(ctx, actor, "file.read", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Read remote file",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"file_size":     resp.FileSize,
			"bytes_read":    resp.BytesRead,
			"is_binary":     resp.IsBinary,
			"eof":           resp.EOF,
		},
	})
	return resp, nil
}

func (s *Service) FileWrite(ctx context.Context, actor Actor, siteID string, req fsmanager.WriteRequest) (*fsmanager.WriteResponse, error) {
	reqPath := sanitizePath(req.Path)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"content_bytes":  len(req.Content),
		"content_sha256": sha256Prefix(req.Content, 16),
		"create_parents": req.CreateParents,
		"overwrite":      req.Overwrite,
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.write", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Denied or failed file write",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.WriteContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.write", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File write failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.recordFSFileWriteCache(site.ID, req, resp)
	s.logActivityWithDetails(ctx, actor, "file.write", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Wrote remote file",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"bytes_written": resp.BytesWritten,
			"mtime":         resp.Mtime,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FilePathExists(ctx context.Context, siteID, remotePath string) (bool, error) {
	return s.FilePathExistsWithRoots(ctx, siteID, remotePath, nil)
}

func (s *Service) FilePathExistsWithRoots(ctx context.Context, siteID, remotePath string, allowedRoots []string) (bool, error) {
	_, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		return false, err
	}
	defer cancel()
	_, err = cli.ReadContext(ctx, fsmanager.ReadRequest{
		Path:         remotePath,
		Mode:         "bytes",
		Offset:       0,
		Limit:        1,
		AllowedRoots: allowedRoots,
	})
	if err == nil {
		return true, nil
	}
	if fsErr, ok := errors.AsType[*fsmanager.Error](err); ok {
		switch fsErr.Code {
		case "path_not_found":
			return false, nil
		case "not_a_file":
			return true, nil
		case "permission_denied":
			// Target exists on disk when the plugin specifically reports unreadable file rather than root denial.
			msg := strings.ToLower(fsErr.Message)
			if strings.Contains(msg, "not readable") || strings.Contains(msg, "cannot open file") {
				return true, nil
			}
		}
	}
	return false, err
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

func defaultTransferOptions(chunkSize int) fsmanager.TransferOptions {
	if chunkSize <= 0 {
		chunkSize = fsmanager.DefaultChunkSize
	}
	return fsmanager.TransferOptions{
		ChunkSize:         chunkSize,
		ChunkMaxRetries:   fsmanager.DefaultChunkMaxRetries,
		ChunkRetryBackoff: fsmanager.DefaultChunkRetryBackoff,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	}
}

type fileUploadSpec struct {
	remotePath       string
	createParents    bool
	opts             fsmanager.TransferOptions
	allowedRoots     []string
	source           string
	extraParams      map[string]any
	summaryDenied    string
	summaryCarrier   string
	summaryFailed    string
	summarySucceeded string
	execute          func(ctx context.Context, cli *fsmanager.Client, opts fsmanager.TransferOptions, onProgress func(fsmanager.TransferProgress)) (*fsmanager.UploadResponse, error)
}

func (s *Service) uploadFileWithOptions(ctx context.Context, actor Actor, siteID string, spec fileUploadSpec) (*fsmanager.UploadResponse, error) {
	reqPath := sanitizePath(spec.remotePath)
	opts := spec.opts
	connPrefs := s.siteConnectionPreferences(ctx, siteID)
	if connPrefs.PayloadSplitBytes > 0 {
		opts.ChunkSize = connPrefs.PayloadSplitBytes
		opts.ForceUnary = true
	} else if len(connPrefs.UploadURLs) > 0 {
		opts.ForceUnary = true
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, spec.allowedRoots)
	params := map[string]any{
		"requested_path":     reqPath,
		"source":             spec.source,
		"create_parents":     spec.createParents,
		"overwrite":          opts.Overwrite == nil || *opts.Overwrite,
		"chunk_size":         opts.ChunkSize,
		"checksum_algorithm": string(opts.ChecksumAlgorithm),
		"verify_checksum":    opts.ChecksumAlgorithm != fsmanager.ChecksumNone,
	}
	maps.Copy(params, spec.extraParams)
	if err := fsmanager.ValidateTransferOptions(opts); err != nil {
		invErr := fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
		s.logActivityWithDetails(ctx, actor, "file.upload", siteID, reqPath, "deny", errorCodeOf(invErr), &store.ActivityDetails{
			Summary:    spec.summaryDenied,
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(invErr),
			HighRisk:   true,
		})
		return nil, invErr
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.upload", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    spec.summaryDenied,
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	if err := validateTransferCarrierForSite(site, TransferDirectionUpload, opts.ChunkSize); err != nil {
		s.logActivityWithDetails(ctx, actor, "file.upload", site.ID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    spec.summaryCarrier,
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if opts.ChunkRetryBackoff <= 0 {
		opts.ChunkRetryBackoff = fsmanager.DefaultChunkRetryBackoff
	}
	resp, err := spec.execute(ctx, cli, opts, func(p fsmanager.TransferProgress) {
		ReportProgress(ctx, float64(p.TransferredBytes), float64(p.TotalBytes), fmt.Sprintf("uploaded %d/%d bytes", p.TransferredBytes, p.TotalBytes))
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.upload", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    spec.summaryFailed,
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.upload", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    spec.summarySucceeded,
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path":      resolved,
			"received_bytes":     resp.ReceivedBytes,
			"sha256":             resp.SHA256,
			"md5":                resp.MD5,
			"checksum_algorithm": string(resp.ChecksumAlgorithm),
			"checksum":           resp.Checksum,
			"checksum_verified":  resp.ChecksumVerified,
			"chunks":             resp.Chunks,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) UploadStream(ctx context.Context, actor Actor, siteID string, req FileUploadStreamRequest) (*fsmanager.UploadResponse, error) {
	return s.uploadFileWithOptions(ctx, actor, siteID, fileUploadSpec{
		remotePath:       req.RemotePath,
		createParents:    req.CreateParents,
		opts:             req.Options,
		allowedRoots:     req.AllowedRoots,
		source:           "stream",
		extraParams:      map[string]any{"size_bytes": req.TotalSize},
		summaryDenied:    "File upload denied or failed",
		summaryCarrier:   "File upload exceeds traffic carrier limit",
		summaryFailed:    "File upload failed",
		summarySucceeded: "Uploaded file to remote site",
		execute: func(ctx context.Context, cli *fsmanager.Client, opts fsmanager.TransferOptions, onProgress func(fsmanager.TransferProgress)) (*fsmanager.UploadResponse, error) {
			return cli.UploadReaderWithOptionsContext(ctx, req.RemotePath, req.Reader, req.TotalSize, req.CreateParents, opts, req.AllowedRoots, onProgress)
		},
	})
}

func (s *Service) UploadLocalFile(ctx context.Context, actor Actor, siteID string, req FileUploadLocalRequest) (*fsmanager.UploadResponse, error) {
	return s.uploadFileWithOptions(ctx, actor, siteID, fileUploadSpec{
		remotePath:       req.RemotePath,
		createParents:    req.CreateParents,
		opts:             req.Options,
		allowedRoots:     req.AllowedRoots,
		source:           "local_file",
		extraParams:      map[string]any{"local_file_name": filepath.Base(req.LocalPath)},
		summaryDenied:    "Local file upload denied or failed",
		summaryCarrier:   "Local file upload exceeds traffic carrier limit",
		summaryFailed:    "Local file upload failed",
		summarySucceeded: "Uploaded local file to remote site",
		execute: func(ctx context.Context, cli *fsmanager.Client, opts fsmanager.TransferOptions, onProgress func(fsmanager.TransferProgress)) (*fsmanager.UploadResponse, error) {
			return cli.UploadFileWithOptionsContext(ctx, req.RemotePath, req.LocalPath, req.CreateParents, opts, req.AllowedRoots, onProgress)
		},
	})
}

func (s *Service) FileUploadReader(ctx context.Context, actor Actor, siteID, remotePath string, r io.Reader, totalSize int64, createParents bool, chunkSize int, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	return s.UploadStream(ctx, actor, siteID, FileUploadStreamRequest{
		RemotePath: remotePath, Reader: r, TotalSize: totalSize, CreateParents: createParents, Options: defaultTransferOptions(chunkSize), AllowedRoots: allowedRoots,
	})
}

func (s *Service) FileUploadReaderWithOptions(ctx context.Context, actor Actor, siteID, remotePath string, r io.Reader, totalSize int64, createParents bool, opts fsmanager.TransferOptions, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	return s.UploadStream(ctx, actor, siteID, FileUploadStreamRequest{
		RemotePath: remotePath, Reader: r, TotalSize: totalSize, CreateParents: createParents, Options: opts, AllowedRoots: allowedRoots,
	})
}

func (s *Service) FileUploadLocal(ctx context.Context, actor Actor, siteID, remotePath, localPath string, createParents bool, chunkSize int, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	return s.UploadLocalFile(ctx, actor, siteID, FileUploadLocalRequest{
		RemotePath: remotePath, LocalPath: localPath, CreateParents: createParents, Options: defaultTransferOptions(chunkSize), AllowedRoots: allowedRoots,
	})
}

func (s *Service) FileUploadLocalWithOptions(ctx context.Context, actor Actor, siteID, remotePath, localPath string, createParents bool, opts fsmanager.TransferOptions, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	return s.UploadLocalFile(ctx, actor, siteID, FileUploadLocalRequest{
		RemotePath: remotePath, LocalPath: localPath, CreateParents: createParents, Options: opts, AllowedRoots: allowedRoots,
	})
}

func (s *Service) FileDownloadToDir(ctx context.Context, actor Actor, siteID, remotePath, baseDir, localDest string, chunkSize int, allowedRoots []string) (*fsmanager.DownloadResponse, error) {
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return nil, err
	}
	safeDest, err := fsmanager.EnsureWithinLocalDir(baseDir, localDest)
	if err != nil {
		reqPath := sanitizePath(remotePath)
		s.logActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Download destination rejected",
			Params:     map[string]any{"requested_path": reqPath, "local_dest": filepath.Base(localDest)},
			TargetPath: reqPath,
			AuthScope:  s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileRead, allowedRoots),
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	return s.DownloadToFile(ctx, actor, siteID, FileDownloadFileRequest{
		RemotePath: remotePath, LocalDest: safeDest, Options: defaultTransferOptions(chunkSize), AllowedRoots: allowedRoots,
	})
}

func (s *Service) FileDownloadToFile(ctx context.Context, actor Actor, siteID, remotePath, localDest string, chunkSize int, allowedRoots []string, enforceWorkspaceDownloads bool) (*fsmanager.DownloadResponse, error) {
	return s.DownloadToFile(ctx, actor, siteID, FileDownloadFileRequest{
		RemotePath: remotePath, LocalDest: localDest, Options: defaultTransferOptions(chunkSize), AllowedRoots: allowedRoots, EnforceWorkspaceDownloads: enforceWorkspaceDownloads,
	})
}

func (s *Service) FileDownloadToFileWithOptions(ctx context.Context, actor Actor, siteID, remotePath, localDest string, opts fsmanager.TransferOptions, allowedRoots []string, enforceWorkspaceDownloads bool) (*fsmanager.DownloadResponse, error) {
	return s.DownloadToFile(ctx, actor, siteID, FileDownloadFileRequest{
		RemotePath: remotePath, LocalDest: localDest, Options: opts, AllowedRoots: allowedRoots, EnforceWorkspaceDownloads: enforceWorkspaceDownloads,
	})
}

func (s *Service) DownloadToFile(ctx context.Context, actor Actor, siteID string, req FileDownloadFileRequest) (*fsmanager.DownloadResponse, error) {
	opts := req.Options
	reqPath := sanitizePath(req.RemotePath)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileRead, req.AllowedRoots)
	params := map[string]any{
		"requested_path":     reqPath,
		"chunk_size":         opts.ChunkSize,
		"checksum_algorithm": string(opts.ChecksumAlgorithm),
		"verify_checksum":    opts.ChecksumAlgorithm != fsmanager.ChecksumNone,
	}
	if err := fsmanager.ValidateTransferOptions(opts); err != nil {
		invErr := fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
		s.logActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, "deny", errorCodeOf(invErr), &store.ActivityDetails{
			Summary:    "File download denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(invErr),
		})
		return nil, invErr
	}
	dest := req.LocalDest
	if req.EnforceWorkspaceDownloads {
		safeDest, err := fsmanager.EnsureWithinLocalDir(s.downloadsDir, req.LocalDest)
		if err != nil {
			s.logActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Download destination rejected",
				Params:     params,
				TargetPath: reqPath,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
			})
			return nil, err
		}
		dest = safeDest
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File download denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	defer cancel()
	if err := validateTransferCarrierForSite(site, TransferDirectionDownload, opts.ChunkSize); err != nil {
		s.logActivityWithDetails(ctx, actor, "file.download", site.ID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File download exceeds traffic carrier limit",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	if opts.ChunkRetryBackoff <= 0 {
		opts.ChunkRetryBackoff = fsmanager.DefaultChunkRetryBackoff
	}
	resp, err := cli.DownloadToFileWithOptionsContext(ctx, req.RemotePath, dest, opts, req.AllowedRoots, func(p fsmanager.TransferProgress) {
		ReportProgress(ctx, float64(p.TransferredBytes), float64(p.TotalBytes), fmt.Sprintf("downloaded %d/%d bytes", p.TransferredBytes, p.TotalBytes))
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.download", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File download failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.download", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Downloaded remote file",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path":      resolved,
			"file_size":          resp.FileSize,
			"sha256":             resp.SHA256,
			"md5":                resp.MD5,
			"checksum_algorithm": string(resp.ChecksumAlgorithm),
			"checksum":           resp.Checksum,
			"checksum_verified":  resp.ChecksumVerified,
			"chunks":             resp.Chunks,
		},
	})
	return resp, nil
}

func (s *Service) FileDelete(ctx context.Context, actor Actor, siteID string, req fsmanager.DeleteRequest) (*fsmanager.DeleteResponse, error) {
	reqPath := sanitizePath(req.Path)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"recursive":      req.Recursive,
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.delete", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File delete denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.DeleteContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.delete", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File delete failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.delete", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Deleted remote path",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"deleted_count": resp.DeletedCount,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileMkdir(ctx context.Context, actor Actor, siteID string, req fsmanager.MkdirRequest) (*fsmanager.MkdirResponse, error) {
	reqPath := sanitizePath(req.Path)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"create_parents": req.CreateParents,
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.mkdir", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Directory creation denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.MkdirContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.mkdir", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Directory creation failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.mkdir", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Created remote directory",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileRename(ctx context.Context, actor Actor, siteID string, req fsmanager.RenameRequest) (*fsmanager.RenameResponse, error) {
	reqPath := sanitizePath(req.Path)
	newPath := sanitizePath(req.NewPath)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"new_path":       newPath,
		"overwrite":      req.Overwrite,
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.rename", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File rename denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.RenameContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.rename", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File rename failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.rename", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Renamed remote path",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"new_path":      newPath,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileCopy(ctx context.Context, actor Actor, siteID string, req fsmanager.CopyRequest) (*fsmanager.CopyResponse, error) {
	reqPath := sanitizePath(req.Path)
	newPath := sanitizePath(req.NewPath)
	recursive := true
	if req.Recursive != nil {
		recursive = *req.Recursive
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"requested_path": reqPath,
		"new_path":       newPath,
		"overwrite":      req.Overwrite,
		"recursive":      recursive,
		"create_parents": req.CreateParents,
	}
	if reqPath == "" || newPath == "" {
		err := fmt.Errorf("%w: path and new_path are required", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.copy", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File copy rejected due to missing source or destination path",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.copy", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File copy denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	req.Path = reqPath
	req.NewPath = newPath
	resp, err := cli.CopyContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.copy", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File copy failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.copy", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Copied remote path",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"new_path":      newPath,
			"copied_files":  resp.CopiedFiles,
			"copied_dirs":   resp.CopiedDirs,
			"bytes_copied":  resp.BytesCopied,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) FileSetAttributes(ctx context.Context, actor Actor, siteID string, req fsmanager.SetAttributesRequest) (*fsmanager.SetAttributesResponse, error) {
	reqPath := sanitizePath(req.Path)
	req.Path = reqPath
	if err := fsmanager.ValidateSetAttributesRequest(req); err != nil {
		return nil, err
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{"requested_path": reqPath}
	if req.Mode != nil {
		params["mode"] = *req.Mode
	}
	if req.Mtime != nil {
		params["mtime"] = *req.Mtime
	}
	if req.Atime != nil {
		params["atime"] = *req.Atime
	}
	site, cli, cancel, err := s.newFSClient(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.setattr", siteID, reqPath, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File attribute edit denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	resp, err := cli.SetAttributesContext(ctx, req)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.setattr", site.ID, reqPath, decisionForFileErr(err), errorCodeOf(err), &store.ActivityDetails{
			Summary:    "File attribute edit failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := sanitizePath(resp.ResolvedPath)
	s.logActivityWithDetails(ctx, actor, "file.setattr", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
		Summary:    "Edited remote file attributes",
		Params:     params,
		TargetPath: resolved,
		AuthScope:  authScope,
		Result: map[string]any{
			"resolved_path": resolved,
			"mode":          resp.Mode,
			"mtime":         resp.Mtime,
			"atime":         resp.Atime,
		},
		HighRisk: true,
	})
	return resp, nil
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

func (s *Service) FilePackArchive(ctx context.Context, actor Actor, siteID string, req FileArchiveRequest) (*FileArchiveResponse, error) {
	cleanPaths := make([]string, 0, len(req.Paths))
	for _, p := range req.Paths {
		if cleaned := sanitizePath(p); cleaned != "" {
			cleanPaths = append(cleanPaths, cleaned)
		}
	}
	output := sanitizePath(req.Output)
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "zip"
	}
	level := 6
	if req.Level != nil {
		level = *req.Level
	}
	includeRoot := true
	if req.IncludeRoot != nil {
		includeRoot = *req.IncludeRoot
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"paths":        cleanPaths,
		"path_count":   len(cleanPaths),
		"output":       output,
		"format":       format,
		"level":        level,
		"overwrite":    req.Overwrite,
		"include_root": includeRoot,
	}
	if req.Password != "" {
		params["password"] = req.Password
		params["encrypted"] = true
	} else {
		params["encrypted"] = false
	}
	if len(cleanPaths) == 0 {
		err := fmt.Errorf("%w: paths is required", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation rejected due to missing input paths",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if output == "" {
		err := fmt.Errorf("%w: output is required", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Archive creation rejected due to missing output path",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	if format != "zip" {
		err := fmt.Errorf("%w: unsupported archive format %q (supported: zip)", ErrInvalidInput, format)
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation rejected due to unsupported format",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if level < 0 || level > 9 {
		err := fmt.Errorf("%w: compression level must be between 0 and 9", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation rejected due to invalid compression level",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if len(req.Password) > 1024 {
		err := fmt.Errorf("%w: password must not exceed 1024 UTF-8 bytes", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation rejected due to invalid password",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if len(req.AllowedRoots) > 0 {
		for _, p := range cleanPaths {
			if err := fsmanager.CheckAllowedRoots(p, req.AllowedRoots); err != nil {
				s.logActivityWithDetails(ctx, actor, "file.archive", siteID, p, "deny", errorCodeOf(err), &store.ActivityDetails{
					Summary:    "Archive creation rejected by allowed_roots boundary",
					Params:     params,
					TargetPath: p,
					AuthScope:  authScope,
					Result:     errorResultDetails(err),
					HighRisk:   true,
				})
				return nil, err
			}
		}
		if err := fsmanager.CheckAllowedRoots(output, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive creation rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: output,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
	}

	archiveWarnings, planErr := archivePlanWarnings(cleanPaths, output)
	if planErr != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(planErr), &store.ActivityDetails{
			Summary:    "Archive creation rejected by local cycle preflight",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(planErr),
			HighRisk:   true,
		})
		return nil, planErr
	}

	timeout := max(s.fileTimeout, 66*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation denied or failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, pluginVer, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, assets.PluginIDArchivePack)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			fErr := &fsmanager.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("archive.pack plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, output, "deny", fErr.Code, &store.ActivityDetails{
				Summary:    "Archive creation unsupported on site runtime",
				Params:     params,
				TargetPath: output,
				AuthScope:  authScope,
				Result:     errorResultDetails(fErr),
				HighRisk:   true,
			})
			return nil, fErr
		}
		s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, output, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation failed to resolve plugin artifact",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}

	overwriteFlag := "0"
	if req.Overwrite {
		overwriteFlag = "1"
	}
	includeRootFlag := "0"
	if includeRoot {
		includeRootFlag = "1"
	}
	args := map[string]any{
		"action":       []byte("compress"),
		"paths":        []byte(strings.Join(cleanPaths, "\n")),
		"output":       []byte(output),
		"format":       []byte(format),
		"level":        []byte(strconv.Itoa(level)),
		"overwrite":    []byte(overwriteFlag),
		"include_root": []byte(includeRootFlag),
	}
	if len(req.AllowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(req.AllowedRoots, "\n"))
	}
	if req.Password != "" {
		args["password"] = []byte(req.Password)
	}

	resp, err := pc.InvokePlugin(reqCtx, session.PluginExecRequest{
		PluginID:    assets.PluginIDArchivePack,
		PluginVer:   pluginVer,
		Payload:     payload,
		ForceInline: false,
		Entry:       entry,
		Args:        args,
		TimeoutMS:   builtinPluginExecDefaultTimeoutMS(assets.PluginIDArchivePack),
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, output, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive creation failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if !resp.OK {
		pErr := &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
		s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, output, "allow", errorCodeOf(pErr), &store.ActivityDetails{
			Summary:    "Archive creation failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(pErr),
			HighRisk:   true,
		})
		return nil, pErr
	}
	if ntlv.ScalarString(resp.Data["ok"]) != "1" {
		code := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_code"]))
		if code == "output_exists" {
			code = "already_exists"
		}
		if code == "" {
			code = "io_error"
		}
		msg := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_message"]))
		if msg == "" {
			msg = code
		}
		fErr := &fsmanager.Error{Code: code, Message: msg}
		s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, output, decisionForFileErr(fErr), fErr.Code, &store.ActivityDetails{
			Summary:    "Archive creation failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(fErr),
			HighRisk:   true,
		})
		return nil, fErr
	}

	archivePath := sanitizePath(ntlv.ScalarString(resp.Data["archive"]))
	if archivePath == "" {
		archivePath = output
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(archivePath, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, archivePath, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive output path rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: archivePath,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
	}
	archiveFormat := strings.TrimSpace(ntlv.ScalarString(resp.Data["format"]))
	if archiveFormat == "" {
		archiveFormat = format
	}
	filesCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["files"])))
	dirsCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["directories"])))
	skippedCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["skipped"])))
	sizeBytes, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["size"])), 10, 64)
	durationMS, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["duration_ms"])), 10, 64)
	if durationMS <= 0 {
		durationMS = resp.DurationMS
	}
	out := &FileArchiveResponse{
		Archive:     archivePath,
		Format:      archiveFormat,
		Files:       filesCount,
		Directories: dirsCount,
		Skipped:     skippedCount,
		Size:        sizeBytes,
		SHA256:      strings.TrimSpace(ntlv.ScalarString(resp.Data["sha256"])),
		DurationMS:  durationMS,
		Encrypted:   strings.TrimSpace(ntlv.ScalarString(resp.Data["encrypted"])) == "1",
		Warnings:    archiveWarnings,
	}
	s.logActivityWithDetails(ctx, actor, "file.archive", site.ID, archivePath, "allow", "ok", &store.ActivityDetails{
		Summary:    "Created remote archive",
		Params:     params,
		TargetPath: archivePath,
		AuthScope:  authScope,
		Result: map[string]any{
			"archive":     out.Archive,
			"format":      out.Format,
			"files":       out.Files,
			"directories": out.Directories,
			"skipped":     out.Skipped,
			"size":        out.Size,
			"sha256":      out.SHA256,
			"duration_ms": out.DurationMS,
		},
		HighRisk: true,
	})
	return out, nil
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

func (s *Service) FileListArchive(ctx context.Context, actor Actor, siteID string, req FileListArchiveRequest) (*FileListArchiveResponse, error) {
	archive := sanitizePath(req.Archive)
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "zip"
	}
	page := req.Page
	if page <= 0 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 200
	}
	if pageSize > 1000 {
		pageSize = 1000
	}
	filter := strings.TrimSpace(req.Filter)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileRead, req.AllowedRoots)
	params := map[string]any{
		"archive":   archive,
		"format":    format,
		"page":      page,
		"page_size": pageSize,
	}
	if filter != "" {
		params["filter"] = filter
	}
	if req.Password != "" {
		params["password"] = req.Password
	}
	if archive == "" {
		err := fmt.Errorf("%w: archive is required", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive.list", siteID, "", "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Archive listing rejected due to missing archive path",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	if format != "zip" {
		err := fmt.Errorf("%w: unsupported archive format %q (supported: zip)", ErrInvalidInput, format)
		s.logActivityWithDetails(ctx, actor, "file.archive.list", siteID, archive, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive listing rejected due to unsupported format",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	if len(req.Password) > 1024 {
		err := fmt.Errorf("%w: password must not exceed 1024 UTF-8 bytes", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive.list", siteID, archive, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive listing rejected due to invalid password",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(archive, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive.list", siteID, archive, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive listing rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: archive,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
			})
			return nil, err
		}
	}

	timeout := max(s.fileTimeout, 66*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive.list", siteID, archive, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive listing denied or failed",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, pluginVer, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, assets.PluginIDArchivePack)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			fErr := &fsmanager.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("archive.pack plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archive, "deny", fErr.Code, &store.ActivityDetails{
				Summary:    "Archive listing unsupported on site runtime",
				Params:     params,
				TargetPath: archive,
				AuthScope:  authScope,
				Result:     errorResultDetails(fErr),
			})
			return nil, fErr
		}
		s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archive, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive listing failed to resolve plugin artifact",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}

	args := map[string]any{
		"action":    []byte("list"),
		"archive":   []byte(archive),
		"format":    []byte(format),
		"page":      []byte(strconv.Itoa(page)),
		"page_size": []byte(strconv.Itoa(pageSize)),
	}
	if filter != "" {
		args["filter"] = []byte(filter)
	}
	if req.Password != "" {
		args["password"] = []byte(req.Password)
	}
	if len(req.AllowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(req.AllowedRoots, "\n"))
	}

	resp, err := pc.InvokePlugin(reqCtx, session.PluginExecRequest{
		PluginID:    assets.PluginIDArchivePack,
		PluginVer:   pluginVer,
		Payload:     payload,
		ForceInline: false,
		Entry:       entry,
		Args:        args,
		TimeoutMS:   builtinPluginExecDefaultTimeoutMS(assets.PluginIDArchivePack),
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archive, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive listing failed",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
		})
		return nil, err
	}
	if !resp.OK {
		pErr := &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
		s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archive, "allow", errorCodeOf(pErr), &store.ActivityDetails{
			Summary:    "Archive listing failed",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(pErr),
		})
		return nil, pErr
	}
	if ntlv.ScalarString(resp.Data["ok"]) != "1" {
		code := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_code"]))
		if code == "" {
			code = "io_error"
		}
		msg := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_message"]))
		if msg == "" {
			msg = code
		}
		fErr := &fsmanager.Error{Code: code, Message: msg}
		s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archive, decisionForFileErr(fErr), fErr.Code, &store.ActivityDetails{
			Summary:    "Archive listing failed",
			Params:     params,
			TargetPath: archive,
			AuthScope:  authScope,
			Result:     errorResultDetails(fErr),
		})
		return nil, fErr
	}

	archivePath := sanitizePath(ntlv.ScalarString(resp.Data["archive"]))
	if archivePath == "" {
		archivePath = archive
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(archivePath, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archivePath, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive path rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: archivePath,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
			})
			return nil, err
		}
	}

	entries := []ArchiveEntry{}
	if rawJSON := strings.TrimSpace(ntlv.ScalarString(resp.Data["entries_json"])); rawJSON != "" {
		if err := json.Unmarshal([]byte(rawJSON), &entries); err != nil {
			return nil, fmt.Errorf("decode archive entries: %w", err)
		}
	}
	sizeBytes, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["size"])), 10, 64)
	totalEntries, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["total_entries"])))
	filteredEntries, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["filtered_entries"])))
	filesCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["files"])))
	dirsCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["directories"])))
	symlinksCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["symlinks"])))
	totalUncomp, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["total_uncompressed_bytes"])), 10, 64)
	violationCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["violation_count"])))
	respPage, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["page"])))
	if respPage <= 0 {
		respPage = page
	}
	respPageSize, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["page_size"])))
	if respPageSize <= 0 {
		respPageSize = pageSize
	}
	archiveFormat := strings.TrimSpace(ntlv.ScalarString(resp.Data["format"]))
	if archiveFormat == "" {
		archiveFormat = format
	}

	out := &FileListArchiveResponse{
		Archive:                archivePath,
		Format:                 archiveFormat,
		Size:                   sizeBytes,
		TotalEntries:           totalEntries,
		FilteredEntries:        filteredEntries,
		Files:                  filesCount,
		Directories:            dirsCount,
		Symlinks:               symlinksCount,
		TotalUncompressedBytes: totalUncomp,
		Safe:                   strings.TrimSpace(ntlv.ScalarString(resp.Data["safe"])) == "1" && violationCount == 0,
		ViolationCount:         violationCount,
		FirstViolation:         strings.TrimSpace(ntlv.ScalarString(resp.Data["first_violation"])),
		Page:                   respPage,
		PageSize:               respPageSize,
		HasMore:                strings.TrimSpace(ntlv.ScalarString(resp.Data["has_more"])) == "1",
		Entries:                entries,
	}
	s.logActivityWithDetails(ctx, actor, "file.archive.list", site.ID, archivePath, "allow", "ok", &store.ActivityDetails{
		Summary:    "Listed remote archive entries",
		Params:     params,
		TargetPath: archivePath,
		AuthScope:  authScope,
		Result: map[string]any{
			"archive":         out.Archive,
			"total_entries":   out.TotalEntries,
			"safe":            out.Safe,
			"violation_count": out.ViolationCount,
		},
	})
	return out, nil
}

func (s *Service) FileExtractArchive(ctx context.Context, actor Actor, siteID string, req FileExtractArchiveRequest) (*FileExtractArchiveResponse, error) {
	archive := sanitizePath(req.Archive)
	output := sanitizePath(req.Output)
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "zip"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeFileWrite, req.AllowedRoots)
	params := map[string]any{
		"archive":   archive,
		"output":    output,
		"format":    format,
		"overwrite": req.Overwrite,
	}
	if req.Password != "" {
		params["password"] = req.Password
	}
	if req.MaxFiles != nil {
		params["max_files"] = *req.MaxFiles
	}
	if req.MaxTotalBytes != nil {
		params["max_total_bytes"] = *req.MaxTotalBytes
	}
	if archive == "" || output == "" {
		err := fmt.Errorf("%w: archive and output are required", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction rejected due to missing archive or output path",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if format != "zip" {
		err := fmt.Errorf("%w: unsupported archive format %q (supported: zip)", ErrInvalidInput, format)
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction rejected due to unsupported format",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if len(req.Password) > 1024 {
		err := fmt.Errorf("%w: password must not exceed 1024 UTF-8 bytes", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction rejected due to invalid password",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if req.MaxFiles != nil && *req.MaxFiles < 0 {
		err := fmt.Errorf("%w: max_files must be >= 0", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction rejected due to invalid max_files",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if req.MaxTotalBytes != nil && *req.MaxTotalBytes < 0 {
		err := fmt.Errorf("%w: max_total_bytes must be >= 0", ErrInvalidInput)
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction rejected due to invalid max_total_bytes",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(archive, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, archive, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive extraction rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: archive,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
		if err := fsmanager.CheckAllowedRoots(output, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive extraction rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: output,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
	}

	timeout := max(s.fileTimeout, 66*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", siteID, output, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction denied or failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, pluginVer, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, assets.PluginIDArchivePack)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			fErr := &fsmanager.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("archive.pack plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, output, "deny", fErr.Code, &store.ActivityDetails{
				Summary:    "Archive extraction unsupported on site runtime",
				Params:     params,
				TargetPath: output,
				AuthScope:  authScope,
				Result:     errorResultDetails(fErr),
				HighRisk:   true,
			})
			return nil, fErr
		}
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, output, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction failed to resolve plugin artifact",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}

	overwriteFlag := "0"
	if req.Overwrite {
		overwriteFlag = "1"
	}
	args := map[string]any{
		"action":    []byte("extract"),
		"archive":   []byte(archive),
		"output":    []byte(output),
		"format":    []byte(format),
		"overwrite": []byte(overwriteFlag),
	}
	if req.MaxFiles != nil {
		args["max_files"] = []byte(strconv.Itoa(*req.MaxFiles))
	}
	if req.MaxTotalBytes != nil {
		args["max_total_bytes"] = []byte(strconv.FormatInt(*req.MaxTotalBytes, 10))
	}
	if req.Password != "" {
		args["password"] = []byte(req.Password)
	}
	if len(req.AllowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(req.AllowedRoots, "\n"))
	}

	resp, err := pc.InvokePlugin(reqCtx, session.PluginExecRequest{
		PluginID:    assets.PluginIDArchivePack,
		PluginVer:   pluginVer,
		Payload:     payload,
		ForceInline: false,
		Entry:       entry,
		Args:        args,
		TimeoutMS:   builtinPluginExecDefaultTimeoutMS(assets.PluginIDArchivePack),
	})
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, output, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Archive extraction failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if !resp.OK {
		pErr := &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, output, "allow", errorCodeOf(pErr), &store.ActivityDetails{
			Summary:    "Archive extraction failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(pErr),
			HighRisk:   true,
		})
		return nil, pErr
	}
	if ntlv.ScalarString(resp.Data["ok"]) != "1" {
		code := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_code"]))
		if code == "" {
			code = "io_error"
		}
		msg := strings.TrimSpace(ntlv.ScalarString(resp.Data["error_message"]))
		if msg == "" {
			msg = code
		}
		fErr := &fsmanager.Error{Code: code, Message: msg}
		s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, output, decisionForFileErr(fErr), fErr.Code, &store.ActivityDetails{
			Summary:    "Archive extraction blocked or failed",
			Params:     params,
			TargetPath: output,
			AuthScope:  authScope,
			Result:     errorResultDetails(fErr),
			HighRisk:   true,
		})
		return nil, fErr
	}

	archivePath := sanitizePath(ntlv.ScalarString(resp.Data["archive"]))
	if archivePath == "" {
		archivePath = archive
	}
	outputPath := sanitizePath(ntlv.ScalarString(resp.Data["output"]))
	if outputPath == "" {
		outputPath = output
	}
	if len(req.AllowedRoots) > 0 {
		if err := fsmanager.CheckAllowedRoots(outputPath, req.AllowedRoots); err != nil {
			s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, outputPath, "deny", errorCodeOf(err), &store.ActivityDetails{
				Summary:    "Archive extraction output rejected by allowed_roots boundary",
				Params:     params,
				TargetPath: outputPath,
				AuthScope:  authScope,
				Result:     errorResultDetails(err),
				HighRisk:   true,
			})
			return nil, err
		}
	}
	archiveFormat := strings.TrimSpace(ntlv.ScalarString(resp.Data["format"]))
	if archiveFormat == "" {
		archiveFormat = format
	}
	filesCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["files"])))
	dirsCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["directories"])))
	symlinksCount, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(resp.Data["symlinks"])))
	bytesExtracted, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["bytes_extracted"])), 10, 64)
	durationMS, _ := strconv.ParseInt(strings.TrimSpace(ntlv.ScalarString(resp.Data["duration_ms"])), 10, 64)
	if durationMS <= 0 {
		durationMS = resp.DurationMS
	}
	out := &FileExtractArchiveResponse{
		Archive:        archivePath,
		Output:         outputPath,
		Format:         archiveFormat,
		Files:          filesCount,
		Directories:    dirsCount,
		Symlinks:       symlinksCount,
		BytesExtracted: bytesExtracted,
		DurationMS:     durationMS,
	}
	s.logActivityWithDetails(ctx, actor, "file.archive.extract", site.ID, outputPath, "allow", "ok", &store.ActivityDetails{
		Summary:    "Extracted remote archive",
		Params:     params,
		TargetPath: outputPath,
		AuthScope:  authScope,
		Result: map[string]any{
			"archive":         out.Archive,
			"output":          out.Output,
			"format":          out.Format,
			"files":           out.Files,
			"directories":     out.Directories,
			"symlinks":        out.Symlinks,
			"bytes_extracted": out.BytesExtracted,
			"duration_ms":     out.DurationMS,
		},
		HighRisk: true,
	})
	return out, nil
}

func (s *Service) ExecCommand(ctx context.Context, actor Actor, siteID string, req cmdexec.ExecRequest) (*cmdexec.ExecResponse, error) {
	identity, identityErr := privilege.NormalizeIdentity(strings.TrimSpace(req.Identity))
	if identityErr != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidInput, identityErr.Error())
	}
	req.Identity = identity
	reqCwd := sanitizePath(req.Cwd)
	reqScope := "admin:cmd_exec"
	if actor.Type == "mcp" {
		reqScope = ScopeCmdExec
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, reqScope, nil)
	params := map[string]any{
		"cmd_summary": summarizeText(req.Cmd, 200),
		"shell":       strings.TrimSpace(req.Shell),
		"identity":    req.Identity,
		"timeout_ms":  req.TimeoutMS,
	}
	if shellPath := strings.TrimSpace(req.ShellPath); shellPath != "" {
		params["shell_path"] = shellPath
	}
	if template := strings.TrimSpace(req.CommandTemplate); template != "" {
		params["command_template"] = summarizeText(template, 200)
	}
	if enc := strings.TrimSpace(req.Encoding); enc != "" {
		params["encoding"] = enc
	}
	if backend := strings.TrimSpace(req.Backend); backend != "" {
		params["backend"] = backend
	}
	if reqCwd != "" {
		params["cwd"] = reqCwd
	}

	if err := cmdexec.ValidateCommandCustomization(req); err != nil {
		s.logActivityWithDetails(ctx, actor, "cmd.exec", siteID, reqCwd, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Command execution rejected due to invalid shell or command template",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if req.EnforceOpsec {
		enabled, opsecErr := s.store.GetOpsecEnabled(ctx)
		if opsecErr != nil {
			// Match the HTTP middleware fail-safe: unknown state counts as on.
			enabled = true
		}
		if enabled {
			blockedErr := &cmdexec.Error{
				Code:    cmdexec.CodeOpsecBlocked,
				Message: "OPSEC mode blocked command execution; disable OPSEC in the warning or while creating the shell connection to continue",
			}
			s.logActivityWithDetails(ctx, actor, "cmd.exec", siteID, reqCwd, "deny", blockedErr.Code, &store.ActivityDetails{
				Summary:    "Command execution blocked by OPSEC mode",
				Params:     params,
				TargetPath: reqCwd,
				AuthScope:  authScope,
				Result:     errorResultDetails(blockedErr),
				HighRisk:   true,
			})
			return nil, blockedErr
		}
	}

	timeout := s.fileTimeout
	if req.TimeoutMS > 0 {
		reqDur := time.Duration(req.TimeoutMS)*time.Millisecond + 6*time.Second
		if reqDur > timeout {
			timeout = reqDur
		}
	}
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "cmd.exec", siteID, reqCwd, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Command execution denied or failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	if _, berr := assets.ResolveBaselinePluginArtifact(cmdexec.PluginID, site.Runtime); berr != nil {
		if errors.Is(berr, assets.ErrUnsupportedRuntime) {
			cErr := &cmdexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("cmd.exec plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "deny", cErr.Code, &store.ActivityDetails{
				Summary:    "Command execution unsupported on site runtime",
				Params:     params,
				TargetPath: reqCwd,
				AuthScope:  authScope,
				Result:     errorResultDetails(cErr),
				HighRisk:   true,
			})
			return nil, cErr
		}
		s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", errorCodeOf(berr), &store.ActivityDetails{
			Summary:    "Command execution failed to resolve plugin artifact",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     errorResultDetails(berr),
			HighRisk:   true,
		})
		return nil, berr
	}
	if strings.TrimSpace(req.Cmd) == "" {
		cErr := &cmdexec.Error{Code: "invalid_command", Message: "command is required"}
		s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", cErr.Code, &store.ActivityDetails{
			Summary:    "Command execution failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     errorResultDetails(cErr),
			HighRisk:   true,
		})
		return nil, cErr
	}
	normalizedEncoding, encErr := cmdexec.NormalizeEncoding(req.Encoding)
	if encErr != nil {
		s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", errorCodeOf(encErr), &store.ActivityDetails{
			Summary:    "Command execution failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     errorResultDetails(encErr),
			HighRisk:   true,
		})
		return nil, encErr
	}
	req.Encoding = normalizedEncoding
	if req.Encoding == cmdexec.EncodingAuto && req.HintCharset == "" {
		req.HintCharset = s.latestSiteCharset(reqCtx, site.ID)
	}
	cmdSession, cmdMeta, bindErr := s.privileges.BindCommandSession(reqCtx, site.ID, req.Identity, pc)
	if bindErr != nil {
		failedMeta := &privilege.CommandMeta{RequestedIdentity: req.Identity}
		s.recordCmdExecHistory(site.ID, req, reqCwd, nil, failedMeta, bindErr)
		s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", errorCodeOf(bindErr), &store.ActivityDetails{
			Summary:    "Command execution privilege binding failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result: map[string]any{
				"requested_identity": req.Identity,
				"effective_identity": "",
				"elevated":           false,
				"error_code":         errorCodeOf(bindErr),
				"error_message":      bindErr.Error(),
			},
			HighRisk: true,
		})
		return nil, bindErr
	}
	payload, entry, _, _, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, cmdexec.PluginID)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			cErr := &cmdexec.Error{Code: "unsupported_runtime", Message: fmt.Sprintf("cmd.exec plugin is not available for runtime %q", site.Runtime)}
			s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "deny", cErr.Code, &store.ActivityDetails{
				Summary:    "Command execution unsupported on site runtime",
				Params:     params,
				TargetPath: reqCwd,
				AuthScope:  authScope,
				Result:     errorResultDetails(cErr),
				HighRisk:   true,
			})
			return nil, cErr
		}
		s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Command execution failed to resolve plugin artifact",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	cli := cmdexec.NewClient(cmdSession, payload, entry)
	resp, err := cli.ExecContext(reqCtx, req)
	if err != nil {
		s.recordCmdExecHistory(site.ID, req, reqCwd, nil, cmdMeta, err)
		s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, reqCwd, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Command execution failed",
			Params:     params,
			TargetPath: reqCwd,
			AuthScope:  authScope,
			Result: map[string]any{
				"requested_identity": cmdMeta.RequestedIdentity,
				"effective_identity": cmdMeta.EffectiveIdentity,
				"elevated":           cmdMeta.Elevated,
				"scope":              cmdMeta.Scope,
				"executor_kind":      cmdMeta.ExecutorKind,
				"error_code":         errorCodeOf(err),
				"error_message":      err.Error(),
			},
			HighRisk: true,
		})
		return nil, err
	}
	resp.Privilege = commandPrivilegeInfo(cmdMeta)
	s.recordCmdExecHistory(site.ID, req, reqCwd, resp, cmdMeta, nil)
	resCode := "ok"
	if resp.TimedOut {
		resCode = "exec_timeout"
	} else if resp.ExitCode != 0 {
		resCode = fmt.Sprintf("exit_%d", resp.ExitCode)
	}
	resolvedCwd := sanitizePath(resp.Cwd)
	s.logActivityWithDetails(ctx, actor, "cmd.exec", site.ID, resolvedCwd, "allow", resCode, &store.ActivityDetails{
		Summary:    "Executed remote command",
		Params:     params,
		TargetPath: resolvedCwd,
		AuthScope:  authScope,
		Result: map[string]any{
			"exit_code":          resp.ExitCode,
			"duration_ms":        resp.DurationMS,
			"backend":            resp.Backend,
			"encoding":           resp.Encoding,
			"cwd":                resolvedCwd,
			"timed_out":          resp.TimedOut,
			"truncated":          resp.Truncated,
			"stdout_bytes":       len(resp.Stdout),
			"stderr_bytes":       len(resp.Stderr),
			"requested_identity": cmdMeta.RequestedIdentity,
			"effective_identity": cmdMeta.EffectiveIdentity,
			"elevated":           cmdMeta.Elevated,
			"scope":              cmdMeta.Scope,
			"executor_kind":      cmdMeta.ExecutorKind,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) recordCmdExecHistory(siteID string, req cmdexec.ExecRequest, reqCwd string, resp *cmdexec.ExecResponse, meta *privilege.CommandMeta, execErr error) {
	if siteID == "" || strings.TrimSpace(req.Cmd) == "" {
		return
	}
	shell := strings.TrimSpace(req.Shell)
	if shell == "" {
		shell = "auto"
	}
	entry := store.CmdExecHistoryEntry{
		ID:        newID("cmdh"),
		SiteID:    siteID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Cmd:       strings.TrimSpace(req.Cmd),
		CwdBefore: reqCwd,
		Shell:     shell,
		Encoding:  req.Encoding,
		Privilege: commandPrivilegeJSON(meta),
	}
	if resp != nil {
		exitCode := resp.ExitCode
		dur := resp.DurationMS
		resolvedCwd := sanitizePath(resp.Cwd)
		if entry.CwdBefore == "" {
			entry.CwdBefore = resolvedCwd
		}
		entry.CwdAfter = resolvedCwd
		entry.Encoding = resp.Encoding
		entry.ExitCode = &exitCode
		entry.Stdout = resp.Stdout
		entry.Stderr = resp.Stderr
		entry.Backend = resp.Backend
		entry.DurationMS = &dur
		entry.Truncated = resp.Truncated
		entry.TimedOut = resp.TimedOut
	} else if execErr != nil {
		entry.ErrorMessage = execErr.Error()
	}
	if _, err := s.store.AppendCmdExecHistory(context.Background(), entry, store.DefaultCmdExecHistoryLimit); err != nil {
		log.Printf("recordCmdExecHistory: persist history for site %s: %v", siteID, err)
	}
}

func commandPrivilegeInfo(meta *privilege.CommandMeta) *cmdexec.PrivilegeInfo {
	if meta == nil {
		return nil
	}
	return meta.AsResponse()
}

func commandPrivilegeJSON(meta *privilege.CommandMeta) json.RawMessage {
	if meta == nil {
		return nil
	}
	raw, err := json.Marshal(meta.AsResponse())
	if err != nil {
		return nil
	}
	return raw
}

func sitePrivilegeConfigChanged(before, after store.Site) bool {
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

func (s *Service) ListCmdExecHistory(ctx context.Context, siteID string, limit int) ([]store.CmdExecHistoryEntry, error) {
	if _, err := s.store.GetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.ListCmdExecHistory(ctx, siteID, limit)
}

func (s *Service) latestSiteCharset(ctx context.Context, siteID string) string {
	if siteID == "" || ctx.Err() != nil {
		return ""
	}
	snapRecord, err := s.store.GetLatestSnapshot(ctx, siteID)
	if err != nil || snapRecord == nil || snapRecord.BodyJSON == "" {
		return ""
	}
	var snap diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(snapRecord.BodyJSON), &snap); err != nil {
		return ""
	}
	if snap.Runtime.Charset == nil {
		return ""
	}
	return strings.TrimSpace(*snap.Runtime.Charset)
}
