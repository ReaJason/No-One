package app

import (
	"context"
	"io"

	appfiles "noone/internal/app/files"
	"noone/internal/cmdexec"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

type (
	FileUploadStreamRequest    = appfiles.FileUploadStreamRequest
	FileUploadLocalRequest     = appfiles.FileUploadLocalRequest
	FileDownloadFileRequest    = appfiles.FileDownloadFileRequest
	FileArchiveRequest         = appfiles.FileArchiveRequest
	FileArchiveResponse        = appfiles.FileArchiveResponse
	ArchiveEntry               = appfiles.ArchiveEntry
	FileListArchiveRequest     = appfiles.FileListArchiveRequest
	FileListArchiveResponse    = appfiles.FileListArchiveResponse
	FileExtractArchiveRequest  = appfiles.FileExtractArchiveRequest
	FileExtractArchiveResponse = appfiles.FileExtractArchiveResponse
)

func decisionForFileErr(err error) string {
	return appfiles.DecisionForFileErr(err)
}

func sitePrivilegeConfigChanged(before, after store.Site) bool {
	return appfiles.SitePrivilegeConfigChanged(before, after)
}

func (s *Service) newFSClient(ctx context.Context, siteID string) (*store.Site, *fsmanager.Client, context.CancelFunc, error) {
	return s.filesSvc.NewFSClient(ctx, siteID)
}

func (s *Service) FileList(ctx context.Context, actor Actor, siteID string, req fsmanager.ListRequest) (*fsmanager.ListResponse, error) {
	return s.filesSvc.FileList(ctx, actor, siteID, req)
}

func (s *Service) FileRead(ctx context.Context, actor Actor, siteID string, req fsmanager.ReadRequest) (*fsmanager.ReadResponse, error) {
	return s.filesSvc.FileRead(ctx, actor, siteID, req)
}

func (s *Service) FileWrite(ctx context.Context, actor Actor, siteID string, req fsmanager.WriteRequest) (*fsmanager.WriteResponse, error) {
	return s.filesSvc.FileWrite(ctx, actor, siteID, req)
}

func (s *Service) FilePathExists(ctx context.Context, siteID, remotePath string) (bool, error) {
	return s.filesSvc.FilePathExists(ctx, siteID, remotePath)
}

func (s *Service) FilePathExistsWithRoots(ctx context.Context, siteID, remotePath string, allowedRoots []string) (bool, error) {
	return s.filesSvc.FilePathExistsWithRoots(ctx, siteID, remotePath, allowedRoots)
}

func (s *Service) UploadStream(ctx context.Context, actor Actor, siteID string, req FileUploadStreamRequest) (*fsmanager.UploadResponse, error) {
	return s.filesSvc.UploadStream(ctx, actor, siteID, req)
}

func (s *Service) UploadLocalFile(ctx context.Context, actor Actor, siteID string, req FileUploadLocalRequest) (*fsmanager.UploadResponse, error) {
	return s.filesSvc.UploadLocalFile(ctx, actor, siteID, req)
}

func (s *Service) FileUploadReader(ctx context.Context, actor Actor, siteID, remotePath string, r io.Reader, totalSize int64, createParents bool, chunkSize int, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	return s.filesSvc.FileUploadReader(ctx, actor, siteID, remotePath, r, totalSize, createParents, chunkSize, allowedRoots)
}

func (s *Service) FileUploadReaderWithOptions(ctx context.Context, actor Actor, siteID, remotePath string, r io.Reader, totalSize int64, createParents bool, opts fsmanager.TransferOptions, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	return s.filesSvc.FileUploadReaderWithOptions(ctx, actor, siteID, remotePath, r, totalSize, createParents, opts, allowedRoots)
}

func (s *Service) FileUploadLocal(ctx context.Context, actor Actor, siteID, remotePath, localPath string, createParents bool, chunkSize int, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	return s.filesSvc.FileUploadLocal(ctx, actor, siteID, remotePath, localPath, createParents, chunkSize, allowedRoots)
}

func (s *Service) FileUploadLocalWithOptions(ctx context.Context, actor Actor, siteID, remotePath, localPath string, createParents bool, opts fsmanager.TransferOptions, allowedRoots []string) (*fsmanager.UploadResponse, error) {
	return s.filesSvc.FileUploadLocalWithOptions(ctx, actor, siteID, remotePath, localPath, createParents, opts, allowedRoots)
}

func (s *Service) FileDownloadToDir(ctx context.Context, actor Actor, siteID, remotePath, baseDir, localDest string, chunkSize int, allowedRoots []string) (*fsmanager.DownloadResponse, error) {
	return s.filesSvc.FileDownloadToDir(ctx, actor, siteID, remotePath, baseDir, localDest, chunkSize, allowedRoots)
}

func (s *Service) FileDownloadToDirWithOptions(ctx context.Context, actor Actor, siteID, remotePath, baseDir, localDest string, opts fsmanager.TransferOptions, allowedRoots []string) (*fsmanager.DownloadResponse, error) {
	return s.filesSvc.FileDownloadToDirWithOptions(ctx, actor, siteID, remotePath, baseDir, localDest, opts, allowedRoots)
}

func (s *Service) FileDownloadToFile(ctx context.Context, actor Actor, siteID, remotePath, localDest string, chunkSize int, allowedRoots []string, enforceWorkspaceDownloads bool) (*fsmanager.DownloadResponse, error) {
	return s.filesSvc.FileDownloadToFile(ctx, actor, siteID, remotePath, localDest, chunkSize, allowedRoots, enforceWorkspaceDownloads)
}

func (s *Service) FileDownloadToFileWithOptions(ctx context.Context, actor Actor, siteID, remotePath, localDest string, opts fsmanager.TransferOptions, allowedRoots []string, enforceWorkspaceDownloads bool) (*fsmanager.DownloadResponse, error) {
	return s.filesSvc.FileDownloadToFileWithOptions(ctx, actor, siteID, remotePath, localDest, opts, allowedRoots, enforceWorkspaceDownloads)
}

func (s *Service) DownloadToFile(ctx context.Context, actor Actor, siteID string, req FileDownloadFileRequest) (*fsmanager.DownloadResponse, error) {
	return s.filesSvc.DownloadToFile(ctx, actor, siteID, req)
}

func (s *Service) FileDelete(ctx context.Context, actor Actor, siteID string, req fsmanager.DeleteRequest) (*fsmanager.DeleteResponse, error) {
	return s.filesSvc.FileDelete(ctx, actor, siteID, req)
}

func (s *Service) FileMkdir(ctx context.Context, actor Actor, siteID string, req fsmanager.MkdirRequest) (*fsmanager.MkdirResponse, error) {
	return s.filesSvc.FileMkdir(ctx, actor, siteID, req)
}

func (s *Service) FileRename(ctx context.Context, actor Actor, siteID string, req fsmanager.RenameRequest) (*fsmanager.RenameResponse, error) {
	return s.filesSvc.FileRename(ctx, actor, siteID, req)
}

func (s *Service) FileCopy(ctx context.Context, actor Actor, siteID string, req fsmanager.CopyRequest) (*fsmanager.CopyResponse, error) {
	return s.filesSvc.FileCopy(ctx, actor, siteID, req)
}

func (s *Service) FileSetAttributes(ctx context.Context, actor Actor, siteID string, req fsmanager.SetAttributesRequest) (*fsmanager.SetAttributesResponse, error) {
	return s.filesSvc.FileSetAttributes(ctx, actor, siteID, req)
}

func (s *Service) FilePackArchive(ctx context.Context, actor Actor, siteID string, req FileArchiveRequest) (*FileArchiveResponse, error) {
	return s.filesSvc.FilePackArchive(ctx, actor, siteID, req)
}

func (s *Service) FileListArchive(ctx context.Context, actor Actor, siteID string, req FileListArchiveRequest) (*FileListArchiveResponse, error) {
	return s.filesSvc.FileListArchive(ctx, actor, siteID, req)
}

func (s *Service) FileExtractArchive(ctx context.Context, actor Actor, siteID string, req FileExtractArchiveRequest) (*FileExtractArchiveResponse, error) {
	return s.filesSvc.FileExtractArchive(ctx, actor, siteID, req)
}

func (s *Service) ExecCommand(ctx context.Context, actor Actor, siteID string, req cmdexec.ExecRequest) (*cmdexec.ExecResponse, error) {
	return s.filesSvc.ExecCommand(ctx, actor, siteID, req)
}

func (s *Service) ListCmdExecHistory(ctx context.Context, siteID string, limit int) ([]store.CmdExecHistoryEntry, error) {
	return s.filesSvc.ListCmdExecHistory(ctx, siteID, limit)
}
