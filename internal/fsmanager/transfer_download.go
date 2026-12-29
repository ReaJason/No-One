package fsmanager

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/session"
)

func (c *Client) DownloadToFileContext(ctx context.Context, remotePath, localDest string, chunkSize int, allowedRoots []string, onProgress func(TransferProgress)) (*DownloadResponse, error) {
	return c.DownloadToFileWithOptionsContext(ctx, remotePath, localDest, TransferOptions{
		ChunkSize:         chunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
		ChunkMaxRetries:   DefaultChunkMaxRetries,
	}, allowedRoots, onProgress)
}

type downloadStreamFallback struct {
	offset          int64
	expectedSize    int64
	expectedMtime   int64
	resolvedPath    string
	completedChunks int
	resumedFrom     int64
	forceUnary      bool
}

func (c *Client) fetchRemoteDownloadDigestWithRetry(
	ctx context.Context,
	remotePath string,
	expectedSize, expectedMtime int64,
	opts TransferOptions,
	allowedRoots []string,
	forceUnary bool,
	onRetry func(),
) (string, string, error) {
	maxRetries := max(opts.ChunkMaxRetries, 0)
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		hashResp, hashErr := c.hashFileContextWithOptions(ctx, remotePath, opts.ChecksumAlgorithm, allowedRoots, forceUnary)
		if hashErr == nil {
			if hashResp.FileSize != expectedSize || hashResp.Mtime != expectedMtime {
				return "", "", &Error{Code: "io_error", Message: "remote file changed during chunked download"}
			}
			return hashResp.SHA256, hashResp.MD5, nil
		}
		if fe, ok := errors.AsType[*Error](hashErr); ok && (fe.Code == "invalid_argument" || fe.Code == "invalid_action") {
			// Fallback for older plugins without dedicated hash action: request trailing 0-byte EOF chunk with digest.
			fbArgs := map[string]any{
				"action":     []byte("download"),
				"path":       []byte(remotePath),
				"offset":     []byte(strconv.FormatInt(expectedSize, 10)),
				"chunk_size": []byte("1"),
			}
			if opts.ChecksumAlgorithm == ChecksumSHA256 {
				fbArgs["with_sha256"] = []byte("1")
			} else {
				fbArgs["with_md5"] = []byte("1")
			}
			fbRes, fbErr := c.execContextWithOptions(ctx, fbArgs, allowedRoots, session.MaxTimeoutMS, forceUnary)
			if fbErr == nil {
				fbSize, sizeErr := strconv.ParseInt(strings.TrimSpace(stringValue(fbRes, "file_size")), 10, 64)
				fbMtime, mtimeErr := strconv.ParseInt(strings.TrimSpace(stringValue(fbRes, "mtime")), 10, 64)
				if sizeErr != nil || mtimeErr != nil || fbSize != expectedSize || fbMtime != expectedMtime {
					return "", "", &Error{Code: "io_error", Message: "remote file changed during chunked download"}
				}
				return strings.ToLower(strings.TrimSpace(stringValue(fbRes, "sha256"))),
					strings.ToLower(strings.TrimSpace(stringValue(fbRes, "md5"))),
					nil
			}
			lastErr = fbErr
		} else {
			lastErr = hashErr
		}
		if !isRetryableChunkError(ctx, lastErr) || attempt >= maxRetries {
			return "", "", lastErr
		}
		if onRetry != nil {
			onRetry()
		}
		if waitErr := waitChunkRetryBackoffWithOptions(ctx, opts, attempt); waitErr != nil {
			return "", "", waitErr
		}
	}
	return "", "", lastErr
}

type chunkedDownloadState struct {
	c                   *Client
	ctx                 context.Context
	remotePath          string
	localDest           string
	partPath            string
	opts                TransferOptions
	allowedRoots        []string
	onProgress          func(TransferProgress)
	hasher              hash.Hash
	pf                  *os.File
	preservePartAllowed bool
	forceUnary          bool
	maxRetries          int
	frameCap            int
	adaptiveCap         int
	adaptiveDowngrade   bool
	separateThreshold   int64
	startedAt           time.Time

	offset            int64
	expectedSize      int64
	expectedMtime     int64
	resolvedPath      string
	resumedFrom       int64
	chunks            int
	retryCount        int
	deferSeparateHash bool
	resumedVerified   bool
	remoteSha         string
	remoteMd5         string
}

func (c *Client) DownloadToFileWithOptionsContext(ctx context.Context, remotePath, localDest string, opts TransferOptions, allowedRoots []string, onProgress func(TransferProgress)) (*DownloadResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := CheckAllowedRoots(remotePath, allowedRoots); err != nil {
		return nil, err
	}
	if err := ValidateTransferOptions(opts); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(localDest), 0o755); err != nil {
		return nil, err
	}
	partPath := strings.TrimSpace(opts.PartFilePath)
	if partPath == "" {
		partPath = localDest + ".part." + randomHex(8)
	} else if err := os.MkdirAll(filepath.Dir(partPath), 0o755); err != nil {
		return nil, err
	}

	var fb *downloadStreamFallback
	if !opts.EffectiveForceUnary() {
		resp, handled, streamFB, err := c.downloadToFileStream(ctx, remotePath, localDest, partPath, opts, allowedRoots, onProgress)
		if handled {
			return resp, err
		}
		fb = streamFB
	}

	d, err := c.newChunkedDownloadState(ctx, remotePath, localDest, partPath, opts, allowedRoots, onProgress, fb)
	if err != nil {
		return nil, err
	}
	return d.run()
}

func (c *Client) newChunkedDownloadState(
	ctx context.Context,
	remotePath, localDest, partPath string,
	opts TransferOptions,
	allowedRoots []string,
	onProgress func(TransferProgress),
	fb *downloadStreamFallback,
) (*chunkedDownloadState, error) {
	hasher := newTransferHasher(opts.ChecksumAlgorithm)
	resumeReq := opts.ResumeOffset
	expectedSize := int64(-1)
	expectedMtime := int64(-1)
	resolvedPath := ""
	resumedChunks := 0
	resumedFrom := int64(0)
	forceUnary := opts.EffectiveForceUnary()
	if fb != nil {
		forceUnary = forceUnary || fb.forceUnary
		if fb.offset > 0 {
			resumeReq = fb.offset
			expectedSize = fb.expectedSize
			expectedMtime = fb.expectedMtime
			resolvedPath = fb.resolvedPath
			resumedChunks = fb.completedChunks
			resumedFrom = fb.resumedFrom
		}
	} else if opts.ResumeOffset > 0 && opts.ExpectedFileSize > 0 {
		expectedSize = opts.ExpectedFileSize
		expectedMtime = opts.ExpectedMtime
		resumedChunks = opts.ResumeCompletedChunks
	}

	pf, startOffset, err := openDownloadPartFile(partPath, resumeReq, expectedSize, hasher)
	if err != nil {
		return nil, err
	}
	offset := startOffset
	if offset == 0 {
		expectedSize = -1
		expectedMtime = -1
		resolvedPath = ""
		resumedChunks = 0
		resumedFrom = 0
	} else if fb == nil || fb.offset == 0 {
		resumedFrom = offset
	}

	frameCap := effectiveDownloadChunkSize(opts.EffectiveMaxChunkBytes())
	separateThreshold := opts.EffectiveSeparateHashThresholdBytes()
	chunks := 0
	if offset > 0 {
		if resumedChunks > 0 {
			chunks = resumedChunks
		} else {
			chunks = calcTotalChunks(offset, frameCap)
		}
	}

	d := &chunkedDownloadState{
		c:                   c,
		ctx:                 ctx,
		remotePath:          remotePath,
		localDest:           localDest,
		partPath:            partPath,
		opts:                opts,
		allowedRoots:        allowedRoots,
		onProgress:          onProgress,
		hasher:              hasher,
		pf:                  pf,
		preservePartAllowed: opts.PreservePartOnError && strings.TrimSpace(opts.PartFilePath) != "",
		forceUnary:          forceUnary,
		maxRetries:          max(opts.ChunkMaxRetries, 0),
		frameCap:            frameCap,
		adaptiveCap:         frameCap,
		adaptiveDowngrade:   opts.EffectiveAdaptiveDowngrade(),
		separateThreshold:   separateThreshold,
		startedAt:           time.Now(),
		offset:              offset,
		expectedSize:        expectedSize,
		expectedMtime:       expectedMtime,
		resolvedPath:        resolvedPath,
		resumedFrom:         resumedFrom,
		chunks:              chunks,
		deferSeparateHash:   expectedSize > separateThreshold && opts.ChecksumAlgorithm != ChecksumNone,
		resumedVerified:     fb != nil && fb.offset > 0,
	}
	if d.offset > 0 && d.expectedSize > 0 {
		curTotal := max(calcResumedTotalChunks(d.chunks, d.expectedSize-d.offset, d.nominalChunkSize()), d.chunks)
		d.reportCheckpoint(curTotal)
		d.reportProgress(curTotal)
		d.emitChunkEvent(TransferChunkEvent{
			Index:            d.chunks,
			Offset:           d.offset,
			Size:             0,
			TransferredBytes: d.offset,
			Status:           "resumed",
			Message:          fmt.Sprintf("resumed download from offset %d", d.offset),
		})
	}
	return d, nil
}

func (d *chunkedDownloadState) nominalChunkSize() int {
	if d.opts.RandomChunkSize {
		avg := (d.opts.MinChunkSizeBytes + d.opts.MaxChunkSizeBytes) / 2
		return max(min(avg, d.adaptiveCap), MinChunkSize)
	}
	return max(min(d.opts.ChunkSize, d.adaptiveCap), MinChunkSize)
}

func (d *chunkedDownloadState) emitChunkEvent(ev TransferChunkEvent) {
	if d.opts.OnChunkEvent != nil {
		d.opts.OnChunkEvent(ev)
	}
}

func (d *chunkedDownloadState) shouldPreservePart(runErr error) bool {
	if !d.preservePartAllowed || d.offset <= 0 {
		return false
	}
	if d.ctx.Err() == nil && IsResumableTransferError(runErr) {
		return true
	}
	return d.opts.PreservePartOnCancel && errors.Is(d.ctx.Err(), context.Canceled)
}

func (d *chunkedDownloadState) finishOnErr(runErr error) {
	if d.shouldPreservePart(runErr) {
		_ = d.pf.Sync()
		_ = d.pf.Close()
		return
	}
	_ = d.pf.Close()
	_ = os.Remove(d.partPath)
}

func (d *chunkedDownloadState) finishClosedOnErr(runErr error) {
	if d.shouldPreservePart(runErr) {
		return
	}
	_ = os.Remove(d.partPath)
}

func (d *chunkedDownloadState) reportProgress(curTotalChunks int) {
	if d.onProgress == nil {
		return
	}
	d.onProgress(TransferProgress{
		TransferredBytes: d.offset,
		TotalBytes:       d.expectedSize,
		CompletedChunks:  d.chunks,
		TotalChunks:      curTotalChunks,
		RetryCount:       d.retryCount,
		ResumedFromBytes: d.resumedFrom,
	})
}

func (d *chunkedDownloadState) reportCheckpoint(curTotalChunks int) {
	if d.opts.OnCheckpoint == nil {
		return
	}
	d.opts.OnCheckpoint(TransferCheckpoint{
		Offset:          d.offset,
		TotalBytes:      d.expectedSize,
		FileMtime:       d.expectedMtime,
		ResolvedPath:    d.resolvedPath,
		PartFilePath:    d.partPath,
		CompletedChunks: d.chunks,
		TotalChunks:     curTotalChunks,
	})
}

type downloadFetchOutcome struct {
	res        map[string]any
	delayMS    int
	durationMS int
	attempts   int
}

func (d *chunkedDownloadState) execDownloadAttempt(args map[string]any, timeoutMS uint32) (map[string]any, error) {
	callCtx := d.ctx
	var cancel context.CancelFunc
	if d.opts.ChunkTimeoutMS > 0 && timeoutMS < session.MaxTimeoutMS {
		callCtx, cancel = context.WithTimeout(d.ctx, time.Duration(timeoutMS)*time.Millisecond+2*time.Second)
		defer cancel()
	}
	return d.c.execContextWithOptions(callCtx, args, d.allowedRoots, timeoutMS, d.forceUnary)
}

func (d *chunkedDownloadState) fetchChunkWithRetry(chunkIndex int) (downloadFetchOutcome, error) {
	delayMS, delayErr := waitChunkJitterDelay(d.ctx, d.opts)
	if delayErr != nil {
		return downloadFetchOutcome{}, delayErr
	}
	timeoutMS := d.opts.EffectiveChunkTimeoutMS()
	start := time.Now()
	var lastErr error
	reqChunkSize := pickNextChunkSize(d.opts, d.adaptiveCap, d.frameCap)
	if d.expectedSize > 0 && d.expectedSize > d.offset {
		remaining := d.expectedSize - d.offset
		if int64(reqChunkSize) > remaining {
			reqChunkSize = max(int(remaining), 1)
		}
	}

	for attempt := 0; attempt <= d.maxRetries; attempt++ {
		args := map[string]any{
			"action":     []byte("download"),
			"path":       []byte(d.remotePath),
			"offset":     []byte(strconv.FormatInt(d.offset, 10)),
			"chunk_size": []byte(strconv.Itoa(reqChunkSize)),
		}
		if d.opts.VerifyPerChunk {
			args["with_chunk_md5"] = []byte("1")
		}
		if !d.deferSeparateHash {
			switch d.opts.ChecksumAlgorithm {
			case ChecksumSHA256:
				args["with_sha256"] = []byte("1")
			case ChecksumMD5:
				args["with_md5"] = []byte("1")
			}
		}
		res, chunkErr := d.execDownloadAttempt(args, timeoutMS)
		if chunkErr == nil {
			chunkBytes := bytesValue(res, "chunk")
			if rawLen := strings.TrimSpace(stringValue(res, "chunk_len")); rawLen != "" {
				if wantLen, parseErr := strconv.Atoi(rawLen); parseErr == nil && wantLen != len(chunkBytes) {
					chunkErr = &Error{
						Code:    "chunk_corrupted",
						Message: fmt.Sprintf("download chunk length mismatch: expected %d, got %d", wantLen, len(chunkBytes)),
					}
				}
			}
			if chunkErr == nil && d.opts.VerifyPerChunk {
				if remoteChunkMd5 := strings.ToLower(strings.TrimSpace(stringValue(res, "chunk_md5"))); remoteChunkMd5 != "" {
					actualMd5 := computeChunkMD5Hex(chunkBytes)
					if actualMd5 != remoteChunkMd5 {
						chunkErr = &Error{
							Code:    "chunk_corrupted",
							Message: fmt.Sprintf("download chunk md5 mismatch: remote=%s local=%s", remoteChunkMd5, actualMd5),
						}
					}
				}
			}
		}
		if chunkErr == nil {
			return downloadFetchOutcome{
				res:        res,
				delayMS:    delayMS,
				durationMS: int(time.Since(start).Milliseconds()),
				attempts:   attempt + 1,
			}, nil
		}
		lastErr = chunkErr
		minFloor := max(MinChunkSize, MinAdaptiveChunkBytes)
		if d.adaptiveDowngrade && d.ctx.Err() == nil && reqChunkSize > minFloor && shouldDowngradeDownloadChunkSize(chunkErr) {
			nextCap := max(reqChunkSize/2, minFloor)
			if reqChunkSize > DefaultChunkSize {
				nextCap = DefaultChunkSize
			}
			d.adaptiveCap = nextCap
			reqChunkSize = nextCap
			d.emitChunkEvent(TransferChunkEvent{
				Index:            chunkIndex,
				Offset:           d.offset,
				Size:             reqChunkSize,
				TransferredBytes: d.offset,
				Attempt:          attempt + 1,
				Status:           "downgraded",
				Message:          fmt.Sprintf("downgraded download chunk size to %d bytes after %v", nextCap, chunkErr),
			})
			attempt--
			continue
		}
		if !isRetryableChunkError(d.ctx, chunkErr) || attempt >= d.maxRetries {
			d.emitChunkEvent(TransferChunkEvent{
				Index:            chunkIndex,
				Offset:           d.offset,
				Size:             reqChunkSize,
				TransferredBytes: d.offset,
				Attempt:          attempt + 1,
				Status:           "failed",
				Message:          chunkErr.Error(),
			})
			return downloadFetchOutcome{}, chunkErr
		}
		evStatus := "retry"
		if fsErr, ok := errors.AsType[*Error](chunkErr); ok && fsErr.Code == "chunk_corrupted" {
			evStatus = "checksum_error"
		}
		d.retryCount++
		d.emitChunkEvent(TransferChunkEvent{
			Index:            chunkIndex,
			Offset:           d.offset,
			Size:             reqChunkSize,
			TransferredBytes: d.offset,
			Attempt:          attempt + 1,
			Status:           evStatus,
			Message:          chunkErr.Error(),
		})
		curTotal := d.chunks
		if d.expectedSize >= 0 {
			curTotal = max(calcResumedTotalChunks(d.chunks, d.expectedSize-d.offset, d.nominalChunkSize()), d.chunks)
		}
		d.reportProgress(curTotal)
		if waitErr := waitChunkRetryBackoffWithOptions(d.ctx, d.opts, attempt); waitErr != nil {
			return downloadFetchOutcome{}, waitErr
		}
	}
	return downloadFetchOutcome{}, lastErr
}

func (d *chunkedDownloadState) validateChunkMetadata(res map[string]any) (restarted bool, err error) {
	fSize, parseErr := strconv.ParseInt(strings.TrimSpace(stringValue(res, "file_size")), 10, 64)
	if parseErr != nil || fSize < 0 {
		return false, &Error{Code: "io_error", Message: "remote plugin returned invalid file_size"}
	}
	fMtime, parseErr := strconv.ParseInt(strings.TrimSpace(stringValue(res, "mtime")), 10, 64)
	if parseErr != nil {
		return false, &Error{Code: "io_error", Message: "remote plugin returned invalid mtime"}
	}

	switch {
	case d.expectedSize < 0:
		d.expectedSize = fSize
		d.expectedMtime = fMtime
		d.resolvedPath = stringValue(res, "resolved_path")
		if err := checkResolvedAllowedRoots(d.resolvedPath, d.allowedRoots); err != nil {
			return false, err
		}
		if d.expectedSize > d.separateThreshold && d.opts.ChecksumAlgorithm != ChecksumNone {
			d.deferSeparateHash = true
		}
		d.resumedVerified = true
	case fSize != d.expectedSize || fMtime != d.expectedMtime:
		if d.offset > 0 && !d.resumedVerified {
			// Remote file changed between failed attempt and resume: reset part file and restart cleanly from 0.
			if resetErr := resetDownloadPartFile(d.pf, d.hasher); resetErr != nil {
				return false, resetErr
			}
			d.offset = 0
			d.resumedFrom = 0
			d.chunks = 0
			d.expectedSize = -1
			d.expectedMtime = -1
			d.resolvedPath = ""
			d.deferSeparateHash = false
			d.resumedVerified = true
			return true, nil
		}
		return false, &Error{Code: "io_error", Message: "remote file changed during chunked download"}
	case !d.resumedVerified:
		d.resolvedPath = stringValue(res, "resolved_path")
		if err := checkResolvedAllowedRoots(d.resolvedPath, d.allowedRoots); err != nil {
			return false, err
		}
		if d.expectedSize > d.separateThreshold && d.opts.ChecksumAlgorithm != ChecksumNone {
			d.deferSeparateHash = true
		}
		d.resumedVerified = true
	}
	return false, nil
}

func (d *chunkedDownloadState) run() (*DownloadResponse, error) {
	for {
		if err := d.ctx.Err(); err != nil {
			d.finishOnErr(err)
			return nil, err
		}
		if d.offset > 0 && d.expectedSize > 0 && d.offset == d.expectedSize {
			d.deferSeparateHash = d.opts.ChecksumAlgorithm != ChecksumNone
			break
		}

		chunkIdx := d.chunks + 1
		fetched, err := d.fetchChunkWithRetry(chunkIdx)
		if err != nil {
			d.finishOnErr(err)
			return nil, err
		}
		res := fetched.res
		restarted, err := d.validateChunkMetadata(res)
		if err != nil {
			d.finishOnErr(err)
			return nil, err
		}
		if restarted {
			continue
		}

		chunkStartOff := d.offset
		chunk := bytesValue(res, "chunk")
		if len(chunk) > 0 {
			if _, err := d.pf.Write(chunk); err != nil {
				d.finishOnErr(err)
				return nil, err
			}
			if d.hasher != nil {
				d.hasher.Write(chunk)
			}
			d.offset += int64(len(chunk))
		}
		d.chunks++
		curTotalChunks := max(calcResumedTotalChunks(d.chunks, d.expectedSize-d.offset, d.nominalChunkSize()), d.chunks)
		d.reportCheckpoint(curTotalChunks)
		d.reportProgress(curTotalChunks)
		d.emitChunkEvent(TransferChunkEvent{
			Index:            d.chunks,
			Offset:           chunkStartOff,
			Size:             len(chunk),
			TransferredBytes: d.offset,
			DelayMS:          fetched.delayMS,
			DurationMS:       fetched.durationMS,
			Attempt:          fetched.attempts,
			Status:           "ok",
		})
		if boolValue(res, "eof") {
			d.remoteSha = strings.ToLower(strings.TrimSpace(stringValue(res, "sha256")))
			d.remoteMd5 = strings.ToLower(strings.TrimSpace(stringValue(res, "md5")))
			break
		}
		if len(chunk) == 0 {
			err := &Error{Code: "io_error", Message: "empty non-eof download chunk"}
			d.finishOnErr(err)
			return nil, err
		}
		if rateErr := throttleTransferRate(d.ctx, d.startedAt, d.offset-d.resumedFrom, d.opts.MaxRateKiBps); rateErr != nil {
			d.finishOnErr(rateErr)
			return nil, rateErr
		}
	}

	if err := d.pf.Sync(); err != nil {
		d.finishOnErr(err)
		return nil, err
	}
	if err := d.pf.Close(); err != nil {
		d.finishClosedOnErr(err)
		return nil, err
	}

	if d.offset != d.expectedSize {
		_ = os.Remove(d.partPath)
		return nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("downloaded %d bytes, expected %d", d.offset, d.expectedSize)}
	}

	if (d.deferSeparateHash || (d.offset > 0 && d.resumedFrom > 0 && d.remoteSha == "" && d.remoteMd5 == "")) &&
		d.opts.ChecksumAlgorithm != ChecksumNone && d.remoteSha == "" && d.remoteMd5 == "" {
		var hashErr error
		d.remoteSha, d.remoteMd5, hashErr = d.c.fetchRemoteDownloadDigestWithRetry(
			d.ctx, d.remotePath, d.expectedSize, d.expectedMtime, d.opts, d.allowedRoots, d.forceUnary,
			func() {
				d.retryCount++
				d.reportProgress(d.chunks)
			},
		)
		if hashErr != nil {
			d.finishClosedOnErr(hashErr)
			return nil, hashErr
		}
	}

	out := &DownloadResponse{
		ResolvedPath:       d.resolvedPath,
		LocalPath:          d.localDest,
		FileSize:           d.expectedSize,
		Mtime:              d.expectedMtime,
		ChecksumAlgorithm:  d.opts.ChecksumAlgorithm,
		Chunks:             d.chunks,
		ResumedFromBytes:   d.resumedFrom,
		ChunkRetries:       d.retryCount,
		EffectiveChunkSize: d.adaptiveCap,
	}
	if err := applyVerifiedDownloadChecksum(out, d.opts.ChecksumAlgorithm, d.hasher, d.remoteSha, d.remoteMd5, d.partPath); err != nil {
		return nil, err
	}
	if err := os.Rename(d.partPath, d.localDest); err != nil {
		_ = os.Remove(d.partPath)
		return nil, err
	}
	if d.opts.PreserveMtime {
		applyMtimeToLocalFile(d.localDest, out.Mtime)
	}
	return out, nil
}

func applyVerifiedDownloadChecksum(out *DownloadResponse, algo ChecksumAlgorithm, hasher hash.Hash, remoteSha, remoteMd5, partPath string) error {
	switch algo {
	case ChecksumSHA256:
		localSha := hex.EncodeToString(hasher.Sum(nil))
		if remoteSha == "" {
			_ = os.Remove(partPath)
			return &Error{Code: "checksum_mismatch", Message: "remote plugin did not return sha256 digest"}
		}
		if remoteSha != localSha {
			_ = os.Remove(partPath)
			return &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("sha256 mismatch: remote=%s local=%s", remoteSha, localSha)}
		}
		out.SHA256 = localSha
		out.Checksum = localSha
		out.ChecksumVerified = true
	case ChecksumMD5:
		localMd5 := hex.EncodeToString(hasher.Sum(nil))
		if remoteMd5 == "" {
			_ = os.Remove(partPath)
			return &Error{Code: "checksum_mismatch", Message: "remote plugin did not return md5 digest"}
		}
		if remoteMd5 != localMd5 {
			_ = os.Remove(partPath)
			return &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("md5 mismatch: remote=%s local=%s", remoteMd5, localMd5)}
		}
		out.MD5 = localMd5
		out.Checksum = localMd5
		out.ChecksumVerified = true
	case ChecksumNone:
		out.ChecksumVerified = false
	}
	return nil
}
