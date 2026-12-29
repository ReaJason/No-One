package webapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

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

type transferOptionsPayload struct {
	ChunkSize                    int    `json:"chunk_size"`
	RandomChunkSize              bool   `json:"random_chunk_size"`
	MinChunkSize                 int    `json:"min_chunk_size"`
	MaxChunkSize                 int    `json:"max_chunk_size"`
	DelayEnabled                 bool   `json:"delay_enabled"`
	MinDelayMS                   int    `json:"min_delay_ms"`
	MaxDelayMS                   int    `json:"max_delay_ms"`
	TransportMode                string `json:"transport_mode"`
	MaxRateKiBps                 int    `json:"max_rate_kibps"`
	ChunkMaxRetries              *int   `json:"chunk_max_retries"`
	ChunkTimeoutMS               int    `json:"chunk_timeout_ms"`
	RetryBackoffBaseMS           int    `json:"retry_backoff_base_ms"`
	RetryBackoffMaxMS            int    `json:"retry_backoff_max_ms"`
	RetryBackoffJitter           *bool  `json:"retry_backoff_jitter"`
	AdaptiveChunkDowngrade       *bool  `json:"adaptive_chunk_downgrade"`
	PinUploadEndpoint            *bool  `json:"pin_upload_endpoint"`
	NodeAffinityRetries          *int   `json:"node_affinity_retries"`
	RemoteStagingMode            string `json:"remote_staging_mode"`
	RemoteTempDir                string `json:"remote_temp_dir"`
	DirectTransferThresholdBytes int    `json:"direct_transfer_threshold_bytes"`
	ConflictPolicy               string `json:"conflict_policy"`
	PersistPartOnRestart         bool   `json:"persist_part_on_restart"`
	PreserveMtime                bool   `json:"preserve_mtime"`
	SourceMtime                  int64  `json:"source_mtime"`
	ChecksumAlgorithm            string `json:"checksum_algorithm"`
	VerifyChecksum               *bool  `json:"verify_checksum"`
	VerifyPerChunk               bool   `json:"verify_per_chunk"`
	SeparateHashThresholdBytes   int64  `json:"separate_hash_threshold_bytes"`
}

func resolveTransferOptionsPayload(in transferOptionsPayload) (fsmanager.TransferOptions, app.ConflictPolicy, error) {
	chunkSize := in.ChunkSize
	if chunkSize == 0 {
		chunkSize = fsmanager.DefaultChunkSize
	}
	retries := fsmanager.DefaultChunkMaxRetries
	if in.ChunkMaxRetries != nil {
		retries = *in.ChunkMaxRetries
	}
	algo, err := fsmanager.ParseChecksumAlgorithm(in.ChecksumAlgorithm, in.VerifyChecksum)
	if err != nil {
		return fsmanager.TransferOptions{}, "", err
	}
	conflictPolicy, err := app.ParseConflictPolicy(in.ConflictPolicy)
	if err != nil {
		return fsmanager.TransferOptions{}, "", err
	}
	opts := fsmanager.TransferOptions{
		ChunkSize:                    chunkSize,
		RandomChunkSize:              in.RandomChunkSize,
		MinChunkSizeBytes:            in.MinChunkSize,
		MaxChunkSizeBytes:            in.MaxChunkSize,
		DelayEnabled:                 in.DelayEnabled,
		MinDelayMS:                   in.MinDelayMS,
		MaxDelayMS:                   in.MaxDelayMS,
		TransportMode:                fsmanager.TransportMode(strings.ToLower(strings.TrimSpace(in.TransportMode))),
		MaxRateKiBps:                 in.MaxRateKiBps,
		ChecksumAlgorithm:            algo,
		VerifyPerChunk:               in.VerifyPerChunk,
		SeparateHashThresholdBytes:   in.SeparateHashThresholdBytes,
		ChunkMaxRetries:              retries,
		ChunkTimeoutMS:               in.ChunkTimeoutMS,
		ChunkRetryJitter:             in.RetryBackoffJitter,
		AdaptiveChunkDowngrade:       in.AdaptiveChunkDowngrade,
		PinUploadEndpoint:            in.PinUploadEndpoint,
		NodeAffinityRetries:          in.NodeAffinityRetries,
		RemoteStagingMode:            fsmanager.RemoteStagingMode(strings.ToLower(strings.TrimSpace(in.RemoteStagingMode))),
		RemoteTempDir:                strings.TrimSpace(in.RemoteTempDir),
		DirectTransferThresholdBytes: in.DirectTransferThresholdBytes,
		PreserveMtime:                in.PreserveMtime,
		SourceMtime:                  in.SourceMtime,
	}
	if in.RetryBackoffBaseMS != 0 {
		if in.RetryBackoffBaseMS < fsmanager.MinRetryBackoffBaseMS || in.RetryBackoffBaseMS > fsmanager.MaxRetryBackoffBaseMS {
			return fsmanager.TransferOptions{}, "", fmt.Errorf("retry_backoff_base_ms must be between %d and %d", fsmanager.MinRetryBackoffBaseMS, fsmanager.MaxRetryBackoffBaseMS)
		}
		opts.ChunkRetryBackoff = time.Duration(in.RetryBackoffBaseMS) * time.Millisecond
	}
	if in.RetryBackoffMaxMS != 0 {
		if in.RetryBackoffMaxMS < fsmanager.MinRetryBackoffMaxMS || in.RetryBackoffMaxMS > fsmanager.MaxRetryBackoffMaxMS {
			return fsmanager.TransferOptions{}, "", fmt.Errorf("retry_backoff_max_ms must be between %d and %d", fsmanager.MinRetryBackoffMaxMS, fsmanager.MaxRetryBackoffMaxMS)
		}
		opts.ChunkRetryMaxBackoff = time.Duration(in.RetryBackoffMaxMS) * time.Millisecond
	}
	if err := fsmanager.ValidateTransferOptions(opts); err != nil {
		return fsmanager.TransferOptions{}, "", err
	}
	return opts, conflictPolicy, nil
}

func parseOptionalIntField(fields map[string]string, key string) (*int, error) {
	clean := strings.TrimSpace(fields[key])
	if clean == "" {
		return nil, nil
	}
	v, err := strconv.Atoi(clean)
	if err != nil {
		return nil, fmt.Errorf("%s must be an integer", key)
	}
	return &v, nil
}

func parseOptionalInt64Field(fields map[string]string, key string) (*int64, error) {
	clean := strings.TrimSpace(fields[key])
	if clean == "" {
		return nil, nil
	}
	v, err := strconv.ParseInt(clean, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%s must be an integer", key)
	}
	return &v, nil
}

func parseTransferOptionsFields(fields map[string]string) (fsmanager.TransferOptions, transferOptionsPayload, app.ConflictPolicy, error) {
	var p transferOptionsPayload
	if v, err := parseOptionalIntField(fields, "chunk_size"); err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	} else if v != nil {
		p.ChunkSize = *v
	}
	if v, err := parseOptionalBoolParam(fields["random_chunk_size"]); err != nil {
		return fsmanager.TransferOptions{}, p, "", fmt.Errorf("random_chunk_size: %w", err)
	} else if v != nil {
		p.RandomChunkSize = *v
	}
	if v, err := parseOptionalIntField(fields, "min_chunk_size"); err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	} else if v != nil {
		p.MinChunkSize = *v
	}
	if v, err := parseOptionalIntField(fields, "max_chunk_size"); err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	} else if v != nil {
		p.MaxChunkSize = *v
	}
	if v, err := parseOptionalBoolParam(fields["delay_enabled"]); err != nil {
		return fsmanager.TransferOptions{}, p, "", fmt.Errorf("delay_enabled: %w", err)
	} else if v != nil {
		p.DelayEnabled = *v
	}
	if v, err := parseOptionalIntField(fields, "min_delay_ms"); err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	} else if v != nil {
		p.MinDelayMS = *v
	}
	if v, err := parseOptionalIntField(fields, "max_delay_ms"); err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	} else if v != nil {
		p.MaxDelayMS = *v
	}
	p.TransportMode = fields["transport_mode"]
	if v, err := parseOptionalIntField(fields, "max_rate_kibps"); err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	} else if v != nil {
		p.MaxRateKiBps = *v
	}
	chunkMaxRetries, err := parseOptionalIntField(fields, "chunk_max_retries")
	if err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	}
	p.ChunkMaxRetries = chunkMaxRetries
	if v, err := parseOptionalIntField(fields, "chunk_timeout_ms"); err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	} else if v != nil {
		p.ChunkTimeoutMS = *v
	}
	if v, err := parseOptionalIntField(fields, "retry_backoff_base_ms"); err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	} else if v != nil {
		p.RetryBackoffBaseMS = *v
	}
	if v, err := parseOptionalIntField(fields, "retry_backoff_max_ms"); err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	} else if v != nil {
		p.RetryBackoffMaxMS = *v
	}
	retryJitter, err := parseOptionalBoolParam(fields["retry_backoff_jitter"])
	if err != nil {
		return fsmanager.TransferOptions{}, p, "", fmt.Errorf("retry_backoff_jitter: %w", err)
	}
	p.RetryBackoffJitter = retryJitter
	adaptiveDowngrade, err := parseOptionalBoolParam(fields["adaptive_chunk_downgrade"])
	if err != nil {
		return fsmanager.TransferOptions{}, p, "", fmt.Errorf("adaptive_chunk_downgrade: %w", err)
	}
	p.AdaptiveChunkDowngrade = adaptiveDowngrade
	pinUploadEndpoint, err := parseOptionalBoolParam(fields["pin_upload_endpoint"])
	if err != nil {
		return fsmanager.TransferOptions{}, p, "", fmt.Errorf("pin_upload_endpoint: %w", err)
	}
	p.PinUploadEndpoint = pinUploadEndpoint
	nodeAffinityRetries, err := parseOptionalIntField(fields, "node_affinity_retries")
	if err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	}
	p.NodeAffinityRetries = nodeAffinityRetries
	p.RemoteStagingMode = fields["remote_staging_mode"]
	p.RemoteTempDir = fields["remote_temp_dir"]
	if v, err := parseOptionalIntField(fields, "direct_transfer_threshold_bytes"); err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	} else if v != nil {
		p.DirectTransferThresholdBytes = *v
	}
	p.ConflictPolicy = fields["conflict_policy"]
	if v, err := parseOptionalBoolParam(fields["persist_part_on_restart"]); err != nil {
		return fsmanager.TransferOptions{}, p, "", fmt.Errorf("persist_part_on_restart: %w", err)
	} else if v != nil {
		p.PersistPartOnRestart = *v
	}
	if v, err := parseOptionalBoolParam(fields["preserve_mtime"]); err != nil {
		return fsmanager.TransferOptions{}, p, "", fmt.Errorf("preserve_mtime: %w", err)
	} else if v != nil {
		p.PreserveMtime = *v
	}
	if v, err := parseOptionalInt64Field(fields, "source_mtime"); err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	} else if v != nil {
		p.SourceMtime = *v
	}
	p.ChecksumAlgorithm = fields["checksum_algorithm"]
	verifyChecksum, err := parseOptionalBoolParam(fields["verify_checksum"])
	if err != nil {
		return fsmanager.TransferOptions{}, p, "", fmt.Errorf("verify_checksum: %w", err)
	}
	p.VerifyChecksum = verifyChecksum
	if v, err := parseOptionalBoolParam(fields["verify_per_chunk"]); err != nil {
		return fsmanager.TransferOptions{}, p, "", fmt.Errorf("verify_per_chunk: %w", err)
	} else if v != nil {
		p.VerifyPerChunk = *v
	}
	if v, err := parseOptionalInt64Field(fields, "separate_hash_threshold_bytes"); err != nil {
		return fsmanager.TransferOptions{}, p, "", err
	} else if v != nil {
		p.SeparateHashThresholdBytes = *v
	}
	opts, conflictPolicy, err := resolveTransferOptionsPayload(p)
	return opts, p, conflictPolicy, err
}

func (s *Server) handleListFileTransfers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resp, err := s.app.ListFileTransfers(r.Context(), r.PathValue("id"), q.Get("direction"), q.Get("status"))
	writeResult(w, http.StatusOK, resp, err)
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
		remotePath    string
		createParents = true
		overwrite     = true
		formFields    = make(map[string]string)
		fileName      string
		stagedPath    string
		stagedSize    int64
		hasFile       bool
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
		default:
			formFields[name] = val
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
	opts, payload, conflictPolicy, err := parseTransferOptionsFields(formFields)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}

	cleanupStaged = false
	retries := opts.ChunkMaxRetries
	task, err := s.app.StartFileUploadTransfer(r.Context(), app.AdminActor(), siteID, app.StartUploadTransferInput{
		RemotePath:                   remotePath,
		FileName:                     fileName,
		StagedFilePath:               stagedPath,
		TotalBytes:                   stagedSize,
		CreateParents:                createParents,
		Overwrite:                    overwrite,
		ConflictPolicy:               conflictPolicy,
		ChunkSize:                    opts.ChunkSize,
		RandomChunkSize:              opts.RandomChunkSize,
		MinChunkSizeBytes:            opts.MinChunkSizeBytes,
		MaxChunkSizeBytes:            opts.MaxChunkSizeBytes,
		DelayEnabled:                 opts.DelayEnabled,
		MinDelayMS:                   opts.MinDelayMS,
		MaxDelayMS:                   opts.MaxDelayMS,
		TransportMode:                opts.TransportMode,
		MaxRateKiBps:                 opts.MaxRateKiBps,
		ChunkMaxRetries:              &retries,
		ChunkTimeoutMS:               opts.ChunkTimeoutMS,
		RetryBackoffBaseMS:           payload.RetryBackoffBaseMS,
		RetryBackoffMaxMS:            payload.RetryBackoffMaxMS,
		RetryBackoffJitter:           opts.ChunkRetryJitter,
		AdaptiveChunkDowngrade:       opts.AdaptiveChunkDowngrade,
		PinUploadEndpoint:            opts.PinUploadEndpoint,
		NodeAffinityRetries:          opts.NodeAffinityRetries,
		RemoteStagingMode:            opts.RemoteStagingMode,
		RemoteTempDir:                opts.RemoteTempDir,
		DirectTransferThresholdBytes: opts.DirectTransferThresholdBytes,
		PersistPartOnRestart:         payload.PersistPartOnRestart,
		PreserveMtime:                opts.PreserveMtime,
		SourceMtime:                  opts.SourceMtime,
		ChecksumAlgorithm:            opts.ChecksumAlgorithm,
		VerifyPerChunk:               opts.VerifyPerChunk,
		SeparateHashThresholdBytes:   opts.SeparateHashThresholdBytes,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"transfer": task})
}

func (s *Server) handleStartFileDownloadTransfer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path        string `json:"path"`
		Destination string `json:"destination"`
		SaveAs      string `json:"save_as"`
		transferOptionsPayload
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeStandard, "") {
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
	opts, conflictPolicy, err := resolveTransferOptionsPayload(body.transferOptionsPayload)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return
	}
	retries := opts.ChunkMaxRetries
	task, err := s.app.StartFileDownloadTransfer(r.Context(), app.AdminActor(), r.PathValue("id"), app.StartDownloadTransferInput{
		RemotePath:                 remotePath,
		Destination:                dest,
		SaveAs:                     body.SaveAs,
		ConflictPolicy:             conflictPolicy,
		ChunkSize:                  opts.ChunkSize,
		RandomChunkSize:            opts.RandomChunkSize,
		MinChunkSizeBytes:          opts.MinChunkSizeBytes,
		MaxChunkSizeBytes:          opts.MaxChunkSizeBytes,
		DelayEnabled:               opts.DelayEnabled,
		MinDelayMS:                 opts.MinDelayMS,
		MaxDelayMS:                 opts.MaxDelayMS,
		TransportMode:              opts.TransportMode,
		MaxRateKiBps:               opts.MaxRateKiBps,
		ChunkMaxRetries:            &retries,
		ChunkTimeoutMS:             opts.ChunkTimeoutMS,
		RetryBackoffBaseMS:         body.RetryBackoffBaseMS,
		RetryBackoffMaxMS:          body.RetryBackoffMaxMS,
		RetryBackoffJitter:         opts.ChunkRetryJitter,
		AdaptiveChunkDowngrade:     opts.AdaptiveChunkDowngrade,
		PersistPartOnRestart:       body.PersistPartOnRestart,
		PreserveMtime:              opts.PreserveMtime,
		ChecksumAlgorithm:          opts.ChecksumAlgorithm,
		VerifyPerChunk:             opts.VerifyPerChunk,
		SeparateHashThresholdBytes: opts.SeparateHashThresholdBytes,
	})
	writeKeyedResult(w, http.StatusAccepted, "transfer", task, err)
}

func (s *Server) handleRetryFileTransfer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ChunkSize                    *int    `json:"chunk_size"`
		RandomChunkSize              *bool   `json:"random_chunk_size"`
		MinChunkSize                 *int    `json:"min_chunk_size"`
		MaxChunkSize                 *int    `json:"max_chunk_size"`
		DelayEnabled                 *bool   `json:"delay_enabled"`
		MinDelayMS                   *int    `json:"min_delay_ms"`
		MaxDelayMS                   *int    `json:"max_delay_ms"`
		TransportMode                *string `json:"transport_mode"`
		MaxRateKiBps                 *int    `json:"max_rate_kibps"`
		ChunkMaxRetries              *int    `json:"chunk_max_retries"`
		ChunkTimeoutMS               *int    `json:"chunk_timeout_ms"`
		RetryBackoffBaseMS           *int    `json:"retry_backoff_base_ms"`
		RetryBackoffMaxMS            *int    `json:"retry_backoff_max_ms"`
		RetryBackoffJitter           *bool   `json:"retry_backoff_jitter"`
		AdaptiveChunkDowngrade       *bool   `json:"adaptive_chunk_downgrade"`
		PinUploadEndpoint            *bool   `json:"pin_upload_endpoint"`
		NodeAffinityRetries          *int    `json:"node_affinity_retries"`
		RemoteStagingMode            *string `json:"remote_staging_mode"`
		RemoteTempDir                *string `json:"remote_temp_dir"`
		DirectTransferThresholdBytes *int    `json:"direct_transfer_threshold_bytes"`
		PersistPartOnRestart         *bool   `json:"persist_part_on_restart"`
		PreserveMtime                *bool   `json:"preserve_mtime"`
		ChecksumAlgorithm            *string `json:"checksum_algorithm"`
		VerifyChecksum               *bool   `json:"verify_checksum"`
		VerifyPerChunk               *bool   `json:"verify_per_chunk"`
		SeparateHashThresholdBytes   *int64  `json:"separate_hash_threshold_bytes"`
		Restart                      bool    `json:"restart"`
	}
	if !decodeJSONOrWriteErr(w, r, &body, decodeOptional, "") {
		return
	}
	retryIn := app.RetryTransferInput{
		ChunkSize:                    body.ChunkSize,
		RandomChunkSize:              body.RandomChunkSize,
		MinChunkSizeBytes:            body.MinChunkSize,
		MaxChunkSizeBytes:            body.MaxChunkSize,
		DelayEnabled:                 body.DelayEnabled,
		MinDelayMS:                   body.MinDelayMS,
		MaxDelayMS:                   body.MaxDelayMS,
		MaxRateKiBps:                 body.MaxRateKiBps,
		ChunkMaxRetries:              body.ChunkMaxRetries,
		ChunkTimeoutMS:               body.ChunkTimeoutMS,
		RetryBackoffBaseMS:           body.RetryBackoffBaseMS,
		RetryBackoffMaxMS:            body.RetryBackoffMaxMS,
		RetryBackoffJitter:           body.RetryBackoffJitter,
		AdaptiveChunkDowngrade:       body.AdaptiveChunkDowngrade,
		PinUploadEndpoint:            body.PinUploadEndpoint,
		NodeAffinityRetries:          body.NodeAffinityRetries,
		RemoteTempDir:                body.RemoteTempDir,
		DirectTransferThresholdBytes: body.DirectTransferThresholdBytes,
		PersistPartOnRestart:         body.PersistPartOnRestart,
		PreserveMtime:                body.PreserveMtime,
		VerifyPerChunk:               body.VerifyPerChunk,
		SeparateHashThresholdBytes:   body.SeparateHashThresholdBytes,
		Restart:                      body.Restart,
	}
	if body.TransportMode != nil {
		m := fsmanager.TransportMode(strings.ToLower(strings.TrimSpace(*body.TransportMode)))
		retryIn.TransportMode = &m
	}
	if body.RemoteStagingMode != nil {
		m := fsmanager.RemoteStagingMode(strings.ToLower(strings.TrimSpace(*body.RemoteStagingMode)))
		retryIn.RemoteStagingMode = &m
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
	writeKeyedResult(w, http.StatusAccepted, "transfer", task, err)
}

func (s *Server) handleDeleteFileTransfer(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("taskId")
	err := s.app.DeleteFileTransfer(r.Context(), r.PathValue("id"), taskID)
	writeResult(w, http.StatusOK, map[string]any{"ok": true, "deleted_transfer_id": taskID}, err)
}

func (s *Server) handleClearFinishedFileTransfers(w http.ResponseWriter, r *http.Request) {
	removed, err := s.app.ClearFinishedFileTransfers(r.Context(), r.PathValue("id"))
	writeResult(w, http.StatusOK, map[string]any{"ok": true, "removed_count": removed}, err)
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
