package files

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"

	"noone/internal/app/hostdeps"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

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

func (s *Service) uploadFileWithOptions(ctx context.Context, actor hostdeps.Actor, siteID string, spec fileUploadSpec) (*fsmanager.UploadResponse, error) {
	reqPath := hostdeps.SanitizePath(spec.remotePath)
	opts := spec.opts
	connPrefs := s.host.SiteConnectionPreferences(ctx, siteID)
	if connPrefs.PayloadSplitBytes > 0 {
		fsmanager.ApplyUploadPayloadSplitCap(&opts, connPrefs.PayloadSplitBytes)
	} else if len(connPrefs.UploadURLs) > 0 {
		opts.ForceUnary = true
	}
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileWrite, spec.allowedRoots)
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
		invErr := fmt.Errorf("%w: %s", hostdeps.ErrInvalidInput, err.Error())
		s.host.LogActivityWithDetails(ctx, actor, "file.upload", siteID, reqPath, "deny", s.host.ErrorCodeOf(invErr), &store.ActivityDetails{
			Summary:    spec.summaryDenied,
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(invErr),
			HighRisk:   true,
		})
		return nil, invErr
	}
	site, cli, cancel, err := s.NewFSClient(ctx, siteID)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.upload", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    spec.summaryDenied,
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer cancel()
	if err := s.host.ValidateTransferCarrierForSite(site, "upload", opts.EffectiveMaxChunkBytes()); err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.upload", site.ID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    spec.summaryCarrier,
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	if opts.ChunkRetryBackoff <= 0 {
		opts.ChunkRetryBackoff = fsmanager.DefaultChunkRetryBackoff
	}
	resp, err := spec.execute(ctx, cli, opts, func(p fsmanager.TransferProgress) {
		s.host.ReportProgress(ctx, float64(p.TransferredBytes), float64(p.TotalBytes), fmt.Sprintf("uploaded %d/%d bytes", p.TransferredBytes, p.TotalBytes))
	})
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.upload", site.ID, reqPath, DecisionForFileErr(err), s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    spec.summaryFailed,
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	resolved := hostdeps.SanitizePath(resp.ResolvedPath)
	s.host.LogActivityWithDetails(ctx, actor, "file.upload", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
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

func (s *Service) UploadStream(ctx context.Context, actor hostdeps.Actor, siteID string, req FileUploadStreamRequest) (*fsmanager.UploadResponse, error) {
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

func (s *Service) UploadLocalFile(ctx context.Context, actor hostdeps.Actor, siteID string, req FileUploadLocalRequest) (*fsmanager.UploadResponse, error) {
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

func (s *Service) FileUploadReader(ctx context.Context, actor hostdeps.Actor, siteID, remotePath string, r io.Reader, totalSize int64, createParents bool, chunkSize int, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	return s.UploadStream(ctx, actor, siteID, FileUploadStreamRequest{
		RemotePath: remotePath, Reader: r, TotalSize: totalSize, CreateParents: createParents, Options: defaultTransferOptions(chunkSize), AllowedRoots: allowedRoots,
	})
}

func (s *Service) FileUploadReaderWithOptions(ctx context.Context, actor hostdeps.Actor, siteID, remotePath string, r io.Reader, totalSize int64, createParents bool, opts fsmanager.TransferOptions, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	return s.UploadStream(ctx, actor, siteID, FileUploadStreamRequest{
		RemotePath: remotePath, Reader: r, TotalSize: totalSize, CreateParents: createParents, Options: opts, AllowedRoots: allowedRoots,
	})
}

func (s *Service) FileUploadLocal(ctx context.Context, actor hostdeps.Actor, siteID, remotePath, localPath string, createParents bool, chunkSize int, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	return s.UploadLocalFile(ctx, actor, siteID, FileUploadLocalRequest{
		RemotePath: remotePath, LocalPath: localPath, CreateParents: createParents, Options: defaultTransferOptions(chunkSize), AllowedRoots: allowedRoots,
	})
}

func (s *Service) FileUploadLocalWithOptions(ctx context.Context, actor hostdeps.Actor, siteID, remotePath, localPath string, createParents bool, opts fsmanager.TransferOptions, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	return s.UploadLocalFile(ctx, actor, siteID, FileUploadLocalRequest{
		RemotePath: remotePath, LocalPath: localPath, CreateParents: createParents, Options: opts, AllowedRoots: allowedRoots,
	})
}

func (s *Service) FileDownloadToDir(ctx context.Context, actor hostdeps.Actor, siteID, remotePath, baseDir, localDest string, chunkSize int, allowedRoots []string) (*fsmanager.DownloadResponse, error) {
	return s.FileDownloadToDirWithOptions(ctx, actor, siteID, remotePath, baseDir, localDest, defaultTransferOptions(chunkSize), allowedRoots)
}

func (s *Service) FileDownloadToDirWithOptions(ctx context.Context, actor hostdeps.Actor, siteID, remotePath, baseDir, localDest string, opts fsmanager.TransferOptions, allowedRoots []string) (*fsmanager.DownloadResponse, error) {
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return nil, err
	}
	safeDest, err := fsmanager.EnsureWithinLocalDir(baseDir, localDest)
	if err != nil {
		reqPath := hostdeps.SanitizePath(remotePath)
		s.host.LogActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "Download destination rejected",
			Params:     map[string]any{"requested_path": reqPath, "local_dest": filepath.Base(localDest)},
			TargetPath: reqPath,
			AuthScope:  s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileRead, allowedRoots),
			Result:     s.host.ErrorResultDetails(err),
		})
		return nil, err
	}
	return s.DownloadToFile(ctx, actor, siteID, FileDownloadFileRequest{
		RemotePath: remotePath, LocalDest: safeDest, Options: opts, AllowedRoots: allowedRoots,
	})
}

func (s *Service) FileDownloadToFile(ctx context.Context, actor hostdeps.Actor, siteID, remotePath, localDest string, chunkSize int, allowedRoots []string, enforceWorkspaceDownloads bool) (*fsmanager.DownloadResponse, error) {
	return s.DownloadToFile(ctx, actor, siteID, FileDownloadFileRequest{
		RemotePath: remotePath, LocalDest: localDest, Options: defaultTransferOptions(chunkSize), AllowedRoots: allowedRoots, EnforceWorkspaceDownloads: enforceWorkspaceDownloads,
	})
}

func (s *Service) FileDownloadToFileWithOptions(ctx context.Context, actor hostdeps.Actor, siteID, remotePath, localDest string, opts fsmanager.TransferOptions, allowedRoots []string, enforceWorkspaceDownloads bool) (*fsmanager.DownloadResponse, error) {
	return s.DownloadToFile(ctx, actor, siteID, FileDownloadFileRequest{
		RemotePath: remotePath, LocalDest: localDest, Options: opts, AllowedRoots: allowedRoots, EnforceWorkspaceDownloads: enforceWorkspaceDownloads,
	})
}

func (s *Service) DownloadToFile(ctx context.Context, actor hostdeps.Actor, siteID string, req FileDownloadFileRequest) (*fsmanager.DownloadResponse, error) {
	opts := req.Options
	reqPath := hostdeps.SanitizePath(req.RemotePath)
	authScope := s.host.BuildActivityAuthScope(ctx, actor, siteID, hostdeps.ScopeFileRead, req.AllowedRoots)
	params := map[string]any{
		"requested_path":     reqPath,
		"chunk_size":         opts.ChunkSize,
		"checksum_algorithm": string(opts.ChecksumAlgorithm),
		"verify_checksum":    opts.ChecksumAlgorithm != fsmanager.ChecksumNone,
	}
	if err := fsmanager.ValidateTransferOptions(opts); err != nil {
		invErr := fmt.Errorf("%w: %s", hostdeps.ErrInvalidInput, err.Error())
		s.host.LogActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, "deny", s.host.ErrorCodeOf(invErr), &store.ActivityDetails{
			Summary:    "File download denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(invErr),
		})
		return nil, invErr
	}
	dest := req.LocalDest
	if req.EnforceWorkspaceDownloads {
		safeDest, err := fsmanager.EnsureWithinLocalDir(s.host.DownloadsDir(), req.LocalDest)
		if err != nil {
			s.host.LogActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
				Summary:    "Download destination rejected",
				Params:     params,
				TargetPath: reqPath,
				AuthScope:  authScope,
				Result:     s.host.ErrorResultDetails(err),
			})
			return nil, err
		}
		dest = safeDest
	}
	site, cli, cancel, err := s.NewFSClient(ctx, siteID)
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.download", siteID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File download denied or failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
		})
		return nil, err
	}
	defer cancel()
	if err := s.host.ValidateTransferCarrierForSite(site, "download", opts.EffectiveMaxChunkBytes()); err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.download", site.ID, reqPath, "deny", s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File download exceeds traffic carrier limit",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
		})
		return nil, err
	}
	if opts.ChunkRetryBackoff <= 0 {
		opts.ChunkRetryBackoff = fsmanager.DefaultChunkRetryBackoff
	}
	resp, err := cli.DownloadToFileWithOptionsContext(ctx, req.RemotePath, dest, opts, req.AllowedRoots, func(p fsmanager.TransferProgress) {
		s.host.ReportProgress(ctx, float64(p.TransferredBytes), float64(p.TotalBytes), fmt.Sprintf("downloaded %d/%d bytes", p.TransferredBytes, p.TotalBytes))
	})
	if err != nil {
		s.host.LogActivityWithDetails(ctx, actor, "file.download", site.ID, reqPath, DecisionForFileErr(err), s.host.ErrorCodeOf(err), &store.ActivityDetails{
			Summary:    "File download failed",
			Params:     params,
			TargetPath: reqPath,
			AuthScope:  authScope,
			Result:     s.host.ErrorResultDetails(err),
		})
		return nil, err
	}
	resolved := hostdeps.SanitizePath(resp.ResolvedPath)
	s.host.LogActivityWithDetails(ctx, actor, "file.download", site.ID, resolved, "allow", "ok", &store.ActivityDetails{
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
