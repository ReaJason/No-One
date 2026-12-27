package webapi

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

// ==================== File Manager ====================

func (s *Server) handleFileList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resp, err := s.app.FileList(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.ListRequest{
		Path:        q.Get("path"),
		Page:        queryInt(r, "page", 1),
		PageSize:    queryInt(r, "page_size", 100),
		Sort:        q.Get("sort"),
		Order:       q.Get("order"),
		ForcePlugin: q.Get("include_attributes") == "1" || strings.EqualFold(q.Get("include_attributes"), "true"),
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileRead(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	offset, _ := strconv.ParseInt(q.Get("offset"), 10, 64)
	resp, err := s.app.FileRead(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.ReadRequest{
		Path:              q.Get("path"),
		Mode:              q.Get("mode"),
		Offset:            offset,
		StartLine:         queryInt(r, "start_line", 1),
		Limit:             queryInt(r, "limit", 0),
		MaxBinaryHexBytes: fsmanager.MaxReadBytes,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileWrite(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path          string `json:"path"`
		Content       string `json:"content"`
		CreateParents bool   `json:"create_parents"`
		Overwrite     *bool  `json:"overwrite"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	overwrite := true
	if body.Overwrite != nil {
		overwrite = *body.Overwrite
	}
	resp, err := s.app.FileWrite(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.WriteRequest{
		Path:          body.Path,
		Content:       []byte(body.Content),
		CreateParents: body.CreateParents,
		Overwrite:     overwrite,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileUpload(w http.ResponseWriter, r *http.Request) {
	// Validate site exists and is not archived BEFORE spooling multipart body to disk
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

	// Cap total upload body to 32 MiB to bound local staging disk usage
	const maxSyncUploadBodyBytes = 32 << 20
	if r.ContentLength > maxSyncUploadBodyBytes {
		writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "upload exceeds 32 MiB limit; use async chunked transfer")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSyncUploadBodyBytes)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", "upload exceeds 32 MiB limit; use async chunked transfer")
			return
		}
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "expected multipart/form-data upload (<= 32 MiB): "+err.Error())
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	remotePath := strings.TrimSpace(r.FormValue("path"))
	if remotePath == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "path is required")
		return
	}
	createParents := r.FormValue("create_parents") == "1" || strings.EqualFold(r.FormValue("create_parents"), "true")
	overwrite := true
	overwriteRaw := strings.TrimSpace(r.FormValue("overwrite"))
	if overwriteRaw == "0" || strings.EqualFold(overwriteRaw, "false") {
		overwrite = false
		exists, err := s.app.FilePathExists(r.Context(), siteID, remotePath)
		if err != nil {
			writeErr(w, err)
			return
		}
		if exists {
			writeErrCode(w, http.StatusConflict, "already_exists", "file already exists: "+remotePath)
			return
		}
	}
	opts, err := parseTransferOptionsForm(r.FormValue("chunk_size"), r.FormValue("checksum_algorithm"), r.FormValue("verify_checksum"), r.FormValue("chunk_max_retries"))
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	opts.Overwrite = &overwrite

	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "file field is required")
		return
	}
	defer file.Close()

	resp, err := s.app.FileUploadReaderWithOptions(r.Context(), app.AdminActor(), siteID, remotePath, file, hdr.Size, createParents, opts, nil)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileDownloadToWorkspace(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path              string `json:"path"`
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
	opts, err := resolveTransferOptionsJSON(body.ChunkSize, body.ChecksumAlgorithm, body.VerifyChecksum, body.ChunkMaxRetries)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	saveAs := strings.TrimSpace(body.SaveAs)
	if saveAs == "" {
		saveAs = fsmanager.RemoteBaseName(remotePath)
	}
	resp, err := s.app.FileDownloadToFileWithOptions(r.Context(), app.AdminActor(), r.PathValue("id"), remotePath, saveAs, opts, nil, true)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	remotePath := strings.TrimSpace(q.Get("path"))
	if remotePath == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "path is required")
		return
	}
	opts, err := parseTransferOptionsForm(q.Get("chunk_size"), q.Get("checksum_algorithm"), q.Get("verify_checksum"), q.Get("chunk_max_retries"))
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	saveAs := strings.TrimSpace(q.Get("save_as"))
	if saveAs == "" {
		saveAs = fsmanager.RemoteBaseName(remotePath)
	}

	// Download via chunked verified transfer into private workspace staging directory (0700)
	stageDir := filepath.Join(s.app.WorkspaceDir(), ".staging")
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		writeErr(w, err)
		return
	}
	tmpFile, err := os.CreateTemp(stageDir, "dl-*")
	if err != nil {
		writeErr(w, err)
		return
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)

	resp, err := s.app.FileDownloadToFileWithOptions(r.Context(), app.AdminActor(), r.PathValue("id"), remotePath, tmpPath, opts, nil, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	f, err := os.Open(tmpPath)
	if err != nil {
		writeErr(w, err)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", formatContentDisposition(saveAs))
	w.Header().Set("Access-Control-Expose-Headers", "Content-Disposition, X-NoOne-SHA256, X-NoOne-MD5, X-NoOne-Checksum, X-NoOne-Checksum-Algorithm")
	w.Header().Set("Content-Length", strconv.FormatInt(resp.FileSize, 10))
	w.Header().Set("X-NoOne-Checksum-Algorithm", string(resp.ChecksumAlgorithm))
	if resp.Checksum != "" {
		w.Header().Set("X-NoOne-Checksum", resp.Checksum)
	}
	if resp.SHA256 != "" {
		w.Header().Set("X-NoOne-SHA256", resp.SHA256)
	}
	if resp.MD5 != "" {
		w.Header().Set("X-NoOne-MD5", resp.MD5)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

func (s *Server) handleFileDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.FileDelete(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.DeleteRequest{
		Path:      body.Path,
		Recursive: body.Recursive,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileMkdir(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path          string `json:"path"`
		CreateParents *bool  `json:"create_parents"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	createParents := true
	if body.CreateParents != nil {
		createParents = *body.CreateParents
	}
	resp, err := s.app.FileMkdir(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.MkdirRequest{
		Path:          body.Path,
		CreateParents: createParents,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileRename(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path      string `json:"path"`
		NewPath   string `json:"new_path"`
		Overwrite bool   `json:"overwrite"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.FileRename(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.RenameRequest{
		Path:      body.Path,
		NewPath:   body.NewPath,
		Overwrite: body.Overwrite,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileCopy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path          string `json:"path"`
		NewPath       string `json:"new_path"`
		Overwrite     bool   `json:"overwrite"`
		Recursive     *bool  `json:"recursive,omitempty"`
		CreateParents bool   `json:"create_parents,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if strings.TrimSpace(body.Path) == "" || strings.TrimSpace(body.NewPath) == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "path and new_path are required")
		return
	}
	resp, err := s.app.FileCopy(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.CopyRequest{
		Path:          body.Path,
		NewPath:       body.NewPath,
		Overwrite:     body.Overwrite,
		Recursive:     body.Recursive,
		CreateParents: body.CreateParents,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileSetAttributes(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path  string `json:"path"`
		Mode  *int   `json:"mode"`
		Mtime *int64 `json:"mtime"`
		Atime *int64 `json:"atime"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	resp, err := s.app.FileSetAttributes(r.Context(), app.AdminActor(), r.PathValue("id"), fsmanager.SetAttributesRequest{
		Path:  body.Path,
		Mode:  body.Mode,
		Mtime: body.Mtime,
		Atime: body.Atime,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileArchive(w http.ResponseWriter, r *http.Request) {
	var body app.FileArchiveRequest
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if len(body.Paths) == 0 || strings.TrimSpace(body.Output) == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "paths and output are required")
		return
	}
	resp, err := s.app.FilePackArchive(r.Context(), app.AdminActor(), r.PathValue("id"), body)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileArchiveList(w http.ResponseWriter, r *http.Request) {
	var body app.FileListArchiveRequest
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if strings.TrimSpace(body.Archive) == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "archive is required")
		return
	}
	resp, err := s.app.FileListArchive(r.Context(), app.AdminActor(), r.PathValue("id"), body)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFileArchiveExtract(w http.ResponseWriter, r *http.Request) {
	var body app.FileExtractArchiveRequest
	if err := decodeJSON(r, &body); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	if strings.TrimSpace(body.Archive) == "" || strings.TrimSpace(body.Output) == "" {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "archive and output are required")
		return
	}
	resp, err := s.app.FileExtractArchive(r.Context(), app.AdminActor(), r.PathValue("id"), body)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// ==================== Command Terminal & Remote Plugin Manager ====================

func (s *Server) handleCmdExec(w http.ResponseWriter, r *http.Request) {
	var in cmdexec.ExecRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	// The OPSEC gate is enforced at the control-plane entry point; the JSON
	// body cannot opt out of it because EnforceOpsec is json:"-".
	in.EnforceOpsec = true
	resp, err := s.app.ExecCommand(r.Context(), app.AdminActor(), r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListCmdExecHistory(w http.ResponseWriter, r *http.Request) {
	limit := store.DefaultCmdExecHistoryLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
			return
		}
		limit = v
	}
	entries, err := s.app.ListCmdExecHistory(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}
