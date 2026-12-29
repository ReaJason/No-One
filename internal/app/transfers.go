package app

import (
	"context"

	apptransfers "noone/internal/app/transfers"
)

type (
	TransferDirection          = apptransfers.TransferDirection
	TransferDestination        = apptransfers.TransferDestination
	TransferStatus             = apptransfers.TransferStatus
	ConflictPolicy             = apptransfers.ConflictPolicy
	FileTransferTask           = apptransfers.FileTransferTask
	FileTransferSummary        = apptransfers.FileTransferSummary
	FileTransferListResponse   = apptransfers.FileTransferListResponse
	StartUploadTransferInput   = apptransfers.StartUploadTransferInput
	StartDownloadTransferInput = apptransfers.StartDownloadTransferInput
	RetryTransferInput         = apptransfers.RetryTransferInput
	TransferArtifact           = apptransfers.TransferArtifact
)

const (
	TransferDirectionUpload   = apptransfers.TransferDirectionUpload
	TransferDirectionDownload = apptransfers.TransferDirectionDownload

	TransferDestRemote    = apptransfers.TransferDestRemote
	TransferDestWorkspace = apptransfers.TransferDestWorkspace
	TransferDestBrowser   = apptransfers.TransferDestBrowser

	TransferStatusQueued    = apptransfers.TransferStatusQueued
	TransferStatusRunning   = apptransfers.TransferStatusRunning
	TransferStatusCompleted = apptransfers.TransferStatusCompleted
	TransferStatusFailed    = apptransfers.TransferStatusFailed
	TransferStatusCanceled  = apptransfers.TransferStatusCanceled

	ConflictAsk       = apptransfers.ConflictAsk
	ConflictOverwrite = apptransfers.ConflictOverwrite
	ConflictSkip      = apptransfers.ConflictSkip
	ConflictRename    = apptransfers.ConflictRename
)

func ParseConflictPolicy(raw string) (ConflictPolicy, error) {
	return apptransfers.ParseConflictPolicy(raw)
}

func isTerminalTransferStatus(st TransferStatus) bool {
	return apptransfers.IsTerminalTransferStatus(st)
}

func (s *Service) TransferStagingDir() (string, error) {
	return s.transfers.EnsureStagingDir()
}

func (s *Service) StartFileUploadTransfer(ctx context.Context, actor Actor, siteID string, in StartUploadTransferInput) (*FileTransferTask, error) {
	return s.transfers.StartFileUploadTransfer(ctx, actor, siteID, in)
}

func (s *Service) StartFileDownloadTransfer(ctx context.Context, actor Actor, siteID string, in StartDownloadTransferInput) (*FileTransferTask, error) {
	return s.transfers.StartFileDownloadTransfer(ctx, actor, siteID, in)
}

func (s *Service) ListFileTransfers(ctx context.Context, siteID, directionFilter, statusFilter string) (*FileTransferListResponse, error) {
	return s.transfers.ListFileTransfers(ctx, siteID, directionFilter, statusFilter)
}

func (s *Service) GetFileTransfer(ctx context.Context, siteID, taskID string) (*FileTransferTask, error) {
	return s.transfers.GetFileTransfer(ctx, siteID, taskID)
}

func (s *Service) CancelFileTransfer(ctx context.Context, actor Actor, siteID, taskID string) (*FileTransferTask, error) {
	return s.transfers.CancelFileTransfer(ctx, actor, siteID, taskID)
}

func (s *Service) RetryFileTransfer(ctx context.Context, actor Actor, siteID, taskID string, in RetryTransferInput) (*FileTransferTask, error) {
	return s.transfers.RetryFileTransfer(ctx, actor, siteID, taskID, in)
}

func (s *Service) DeleteFileTransfer(ctx context.Context, siteID, taskID string) error {
	return s.transfers.DeleteFileTransfer(ctx, siteID, taskID)
}

func (s *Service) ClearFinishedFileTransfers(ctx context.Context, siteID string) (int, error) {
	return s.transfers.ClearFinishedFileTransfers(ctx, siteID)
}

func (s *Service) GetFileTransferArtifact(ctx context.Context, siteID, taskID string) (*TransferArtifact, error) {
	return s.transfers.GetFileTransferArtifact(ctx, siteID, taskID)
}
