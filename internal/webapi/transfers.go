package webapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"noone/internal/app"
	"noone/internal/fsmanager"
)

const maxAsyncUploadBodyBytes = 512 << 20

func parseOptionalBoolParam(raw string) (*bool, error) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == "" {
		return nil, nil
	}
	switch clean {
	case "1", "true":
		v := true
		return &v, nil
	case "0", "false":
		v := false
		return &v, nil
	default:
		return nil, fmt.Errorf("invalid boolean value %q", raw)
	}
}

func resolveTransferOptionsJSON(chunkSize int, checksumAlgoRaw string, verify *bool, chunkMaxRetries *int) (fsmanager.TransferOptions, error) {
	if chunkSize == 0 {
		chunkSize = fsmanager.DefaultChunkSize
	}
	retries := fsmanager.DefaultChunkMaxRetries
	if chunkMaxRetries != nil {
		retries = *chunkMaxRetries
	}
	algo, err := fsmanager.ParseChecksumAlgorithm(checksumAlgoRaw, verify)
	if err != nil {
		return fsmanager.TransferOptions{}, err
	}
	opts := fsmanager.TransferOptions{
		ChunkSize:         chunkSize,
		ChunkMaxRetries:   retries,
		ChecksumAlgorithm: algo,
	}
	if err := fsmanager.ValidateTransferOptions(opts); err != nil {
		return fsmanager.TransferOptions{}, err
	}
	return opts, nil
}

func parseTransferOptionsForm(chunkSizeRaw, checksumAlgoRaw, verifyRaw, chunkMaxRetriesRaw string) (fsmanager.TransferOptions, error) {
	chunkSize := fsmanager.DefaultChunkSize
	if clean := strings.TrimSpace(chunkSizeRaw); clean != "" {
		cs, err := strconv.Atoi(clean)
		if err != nil {
			return fsmanager.TransferOptions{}, errors.New("chunk_size must be an integer")
		}
		chunkSize = cs
	}
	var chunkMaxRetries *int
	if clean := strings.TrimSpace(chunkMaxRetriesRaw); clean != "" {
		r, err := strconv.Atoi(clean)
		if err != nil {
			return fsmanager.TransferOptions{}, errors.New("chunk_max_retries must be an integer")
		}
		chunkMaxRetries = &r
	}
	verify, err := parseOptionalBoolParam(verifyRaw)
	if err != nil {
		return fsmanager.TransferOptions{}, fmt.Errorf("verify_checksum: %w", err)
	}
	return resolveTransferOptionsJSON(chunkSize, checksumAlgoRaw, verify, chunkMaxRetries)
}

func (s *Server) handleListFileTransfers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resp, err := s.app.ListFileTransfers(r.Context(), r.PathValue("id"), q.Get("direction"), q.Get("status"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetFileTransfer(w http.ResponseWriter, r *http.Request) {
	task, err := s.app.GetFileTransfer(r.Context(), r.PathValue("id"), r.PathValue("taskId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"transfer": task})
}

func (s *Server) handleStartFileUploadTransfer(w http.ResponseWriter, r *http.Request) {
	siteID := r.PathValue("id")
	site, err := s.app.GetSite(r.Context(), siteID)
	if err != nil {
		writeErr(w, err)
		return
	}
	if site.ArchivedAt != nil {
		writeErr(w, app.ErrSiteArchived)
		return
	}

	if r.ContentLength > maxAsyncUploadBodyBytes {
		writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "upload exceeds 512 MiB limit")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAsyncUploadBodyBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "expected multipart/form-data upload: "+err.Error())
		return
	}

	stageDir, err := s.app.TransferStagingDir()
	if err != nil {
		writeErr(w, err)
		return
	}

	var (
		remotePath         string
		createParents      = true
		overwrite          = true
		chunkSizeRaw       string
		chunkMaxRetriesRaw string
		checksumAlgoRaw    string
		verifyRaw          string
		fileName           string
		stagedPath         string
		stagedSize         int64
		hasFile            bool
	)
	cleanupStaged := true
	defer func() {
		if cleanupStaged && stagedPath != "" {
			_ = os.Remove(stagedPath)
		}
	}()

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "upload exceeds 512 MiB limit")
				return
			}
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "failed to read multipart upload: "+err.Error())
			return
		}
		name := part.FormName()
		if name == "file" {
			if hasFile {
				_ = part.Close()
				writeErrCode(w, http.StatusBadRequest, "invalid_input", "only one file part is accepted per transfer request")
				return
			}
			tmpFile, err := os.CreateTemp(stageDir, "up-*.stage")
			if err != nil {
				_ = part.Close()
				writeErr(w, err)
				return
			}
			stagedPath = tmpFile.Name()
			n, copyErr := io.Copy(tmpFile, part)
			closeErr := tmpFile.Close()
			_ = part.Close()
			if copyErr != nil {
				if _, ok := errors.AsType[*http.MaxBytesError](copyErr); ok {
					writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "upload exceeds 512 MiB limit")
					return
				}
				writeErrCode(w, http.StatusBadRequest, "invalid_input", "failed to stage upload file (<= 512 MiB): "+copyErr.Error())
				return
			}
			if closeErr != nil {
				writeErr(w, closeErr)
				return
			}
			stagedSize = n
			fileName = strings.TrimSpace(part.FileName())
			hasFile = true
			continue
		}

		rawVal, readErr := io.ReadAll(io.LimitReader(part, 64*1024))
		_ = part.Close()
		if readErr != nil {
			if _, ok := errors.AsType[*http.MaxBytesError](readErr); ok {
				writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "upload exceeds 512 MiB limit")
				return
			}
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "failed to read form field "+name)
			return
		}
		val := strings.TrimSpace(string(rawVal))
		switch name {
		case "path":
			remotePath = val
		case "create_parents":
			if v, err := parseOptionalBoolParam(val); err != nil {
				writeErrCode(w, http.StatusBadRequest, "invalid_input", "create_parents: "+err.Error())
				return
			} else if v != nil {
				createParents = *v
			}
		case "overwrite":
			if v, err := parseOptionalBoolParam(val); err != nil {
				writeErrCode(w, http.StatusBadRequest, "invalid_input", "overwrite: "+err.Error())
				return
			} else if v != nil {
				overwrite = *v
			}
		case "chunk_size":
			chunkSizeRaw = val
		case "chunk_max_retries":
			chunkMaxRetriesRaw = val
		case "checksum_algorithm":
			checksumAlgoRaw = val
		case "verify_checksum":
			verifyRaw = val
		}
	}

	if !hasFile {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "file field is required")
		return
	}
	if remotePath == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "path is required")
		return
	}
	opts, err := parseTransferOptionsForm(chunkSizeRaw, checksumAlgoRaw, verifyRaw, chunkMaxRetriesRaw)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}

	cleanupStaged = false
	retries := opts.ChunkMaxRetries
	task, err := s.app.StartFileUploadTransfer(r.Context(), app.AdminActor(), siteID, app.StartUploadTransferInput{
		RemotePath:        remotePath,
		FileName:          fileName,
		StagedFilePath:    stagedPath,
		TotalBytes:        stagedSize,
		CreateParents:     createParents,
		Overwrite:         overwrite,
		ChunkSize:         opts.ChunkSize,
		ChunkMaxRetries:   &retries,
		ChecksumAlgorithm: opts.ChecksumAlgorithm,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"transfer": task})
}

func (s *Server) handleStartFileDownloadTransfer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path              string `json:"path"`
		Destination       string `json:"destination"`
		SaveAs            string `json:"save_as"`
		ChunkSize         int    `json:"chunk_size"`
		ChunkMaxRetries   *int   `json:"chunk_max_retries"`
		ChecksumAlgorithm string `json:"checksum_algorithm"`
		VerifyChecksum    *bool  `json:"verify_checksum"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	remotePath := strings.TrimSpace(body.Path)
	if remotePath == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "path is required")
		return
	}
	dest := app.TransferDestination(strings.ToLower(strings.TrimSpace(body.Destination)))
	if dest == "" {
		dest = app.TransferDestWorkspace
	}
	if dest != app.TransferDestWorkspace && dest != app.TransferDestBrowser {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "destination must be workspace or browser")
		return
	}
	opts, err := resolveTransferOptionsJSON(body.ChunkSize, body.ChecksumAlgorithm, body.VerifyChecksum, body.ChunkMaxRetries)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	retries := opts.ChunkMaxRetries
	task, err := s.app.StartFileDownloadTransfer(r.Context(), app.AdminActor(), r.PathValue("id"), app.StartDownloadTransferInput{
		RemotePath:        remotePath,
		Destination:       dest,
		SaveAs:            body.SaveAs,
		ChunkSize:         opts.ChunkSize,
		ChunkMaxRetries:   &retries,
		ChecksumAlgorithm: opts.ChecksumAlgorithm,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"transfer": task})
}

func (s *Server) handleCancelFileTransfer(w http.ResponseWriter, r *http.Request) {
	task, err := s.app.CancelFileTransfer(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("taskId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"transfer": task})
}

func (s *Server) handleRetryFileTransfer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ChunkSize         *int    `json:"chunk_size"`
		ChunkMaxRetries   *int    `json:"chunk_max_retries"`
		ChecksumAlgorithm *string `json:"checksum_algorithm"`
		VerifyChecksum    *bool   `json:"verify_checksum"`
		Restart           bool    `json:"restart"`
	}
	if err := decodeOptionalJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	var retryIn app.RetryTransferInput
	retryIn.Restart = body.Restart
	if body.ChunkSize != nil {
		retryIn.ChunkSize = body.ChunkSize
	}
	if body.ChunkMaxRetries != nil {
		retryIn.ChunkMaxRetries = body.ChunkMaxRetries
	}
	if body.ChecksumAlgorithm != nil || body.VerifyChecksum != nil {
		rawAlgo := ""
		if body.ChecksumAlgorithm != nil {
			rawAlgo = *body.ChecksumAlgorithm
		}
		algo, err := fsmanager.ParseChecksumAlgorithm(rawAlgo, body.VerifyChecksum)
		if err != nil {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
			return
		}
		retryIn.ChecksumAlgorithm = &algo
	}
	task, err := s.app.RetryFileTransfer(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue("taskId"), retryIn)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"transfer": task})
}

func (s *Server) handleDeleteFileTransfer(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("taskId")
	if err := s.app.DeleteFileTransfer(r.Context(), r.PathValue("id"), taskID); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"deleted_transfer_id": taskID,
	})
}

func (s *Server) handleClearFinishedFileTransfers(w http.ResponseWriter, r *http.Request) {
	removed, err := s.app.ClearFinishedFileTransfers(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"removed_count": removed,
	})
}

func (s *Server) handleDownloadFileTransferArtifact(w http.ResponseWriter, r *http.Request) {
	art, err := s.app.GetFileTransferArtifact(r.Context(), r.PathValue("id"), r.PathValue("taskId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	f, err := os.Open(art.Path)
	if err != nil {
		writeErr(w, err)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", formatContentDisposition(art.FileName))
	w.Header().Set("Access-Control-Expose-Headers", "Content-Disposition, X-NoOne-SHA256, X-NoOne-MD5, X-NoOne-Checksum, X-NoOne-Checksum-Algorithm")
	w.Header().Set("Content-Length", strconv.FormatInt(art.SizeBytes, 10))
	w.Header().Set("X-NoOne-Checksum-Algorithm", string(art.ChecksumAlgorithm))
	if art.Checksum != "" {
		w.Header().Set("X-NoOne-Checksum", art.Checksum)
	}
	if art.SHA256 != "" {
		w.Header().Set("X-NoOne-SHA256", art.SHA256)
	}
	if art.MD5 != "" {
		w.Header().Set("X-NoOne-MD5", art.MD5)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

func (s *Server) saveArtifactDesktop(w http.ResponseWriter, fileName, filePath string) {
	if s.fileSaver == nil {
		writeErrCode(w, http.StatusNotImplemented, "desktop_unavailable", "native save dialog is only available in desktop mode")
		return
	}
	filename := sanitizeDownloadName(fileName)
	var (
		savedPath string
		canceled  bool
		err       error
	)
	if pathSaver, ok := s.fileSaver.(FilePathSaver); ok {
		savedPath, canceled, err = pathSaver.SaveFileFromPath(filename, filePath)
	} else {
		raw, readErr := os.ReadFile(filePath)
		if readErr != nil {
			writeErr(w, readErr)
			return
		}
		savedPath, canceled, err = s.fileSaver.SaveFile(filename, raw)
	}
	if err != nil {
		writeErrCode(w, http.StatusInternalServerError, "io_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"saved":    !canceled,
		"canceled": canceled,
		"path":     savedPath,
	})
}

func (s *Server) handleSaveFileTransferArtifactDesktop(w http.ResponseWriter, r *http.Request) {
	art, err := s.app.GetFileTransferArtifact(r.Context(), r.PathValue("id"), r.PathValue("taskId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	s.saveArtifactDesktop(w, art.FileName, art.Path)
}
