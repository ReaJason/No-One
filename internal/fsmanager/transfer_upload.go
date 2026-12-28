package fsmanager

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/session"
)

func (c *Client) UploadReaderContext(ctx context.Context, remotePath string, r io.Reader, totalSize int64, createParents bool, chunkSize int, allowedRoots []string, onProgress func(TransferProgress)) (*UploadResponse, error) {
	return c.UploadReaderWithOptionsContext(ctx, remotePath, r, totalSize, createParents, TransferOptions{
		ChunkSize:         chunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
		ChunkMaxRetries:   DefaultChunkMaxRetries,
	}, allowedRoots, onProgress)
}

func (c *Client) resolveUploadResumeOffset(ctx context.Context, uploadID string, totalSize int64, opts TransferOptions, allowedRoots []string, onRetry func()) (int64, bool, error) {
	if opts.ResumeOffset <= 0 {
		return 0, false, nil
	}
	maxRetries := max(opts.ChunkMaxRetries, 0)
	baseBackoff := chunkRetryBaseBackoff(opts)
	var probe *UploadProbeResult
	var err error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		probe, err = c.QueryUploadOffsetContext(ctx, uploadID, allowedRoots)
		if err == nil {
			break
		}
		if !isRetryableChunkError(ctx, err) || attempt >= maxRetries {
			return 0, false, err
		}
		if onRetry != nil {
			onRetry()
		}
		if waitErr := waitChunkRetryBackoff(ctx, baseBackoff, attempt); waitErr != nil {
			return 0, false, waitErr
		}
	}
	if probe != nil && probe.Supported {
		if probe.Exists && probe.ReceivedBytes > 0 && (totalSize < 0 || probe.ReceivedBytes <= totalSize) {
			return probe.ReceivedBytes, true, nil
		}
		return 0, true, nil
	}
	if probe == nil || !probe.LegacyStrictOffset {
		return 0, false, nil
	}
	if totalSize >= 0 && opts.ResumeOffset > totalSize {
		return 0, false, nil
	}
	return opts.ResumeOffset, false, nil
}

type chunkedUploadState struct {
	c                  *Client
	ctx                context.Context
	remotePath         string
	r                  io.Reader
	totalSize          int64
	createParents      bool
	opts               TransferOptions
	allowedRoots       []string
	onProgress         func(TransferProgress)
	uploadID           string
	overwriteFlag      []byte
	hasher             hash.Hash
	effectiveChunkSize int
	buf                []byte
	maxRetries         int
	baseBackoff        time.Duration
	canSeek            bool
	probeSupported     bool
	realignedOnce      bool

	offset        int64
	resumedFrom   int64
	chunks        int
	totalChunks   int
	retryCount    int
	remoteStarted bool
	committed     bool
	lastResolved  string
}

func (c *Client) UploadReaderWithOptionsContext(ctx context.Context, remotePath string, r io.Reader, totalSize int64, createParents bool, opts TransferOptions, allowedRoots []string, onProgress func(TransferProgress)) (*UploadResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := CheckAllowedRoots(remotePath, allowedRoots); err != nil {
		return nil, err
	}
	if err := rejectTraversalPath("path", remotePath); err != nil {
		return nil, err
	}
	if err := ValidateTransferOptions(opts); err != nil {
		return nil, err
	}
	if !opts.ForceUnary && !createParents && opts.ResumeOffset <= 0 {
		if resp, handled, err := c.uploadReaderStream(ctx, remotePath, r, totalSize, opts, allowedRoots, onProgress); handled {
			return resp, err
		}
	}
	if _, _, _, err := c.resolveArtifact(ctx); err != nil {
		return nil, err
	}

	uploadID := strings.TrimSpace(opts.UploadID)
	if uploadID == "" {
		uploadID = randomHex(12)
	}
	effectiveChunkSize := c.effectiveUploadChunkSize(opts.ChunkSize)
	_, canSeek := r.(io.ReadSeeker)
	u := &chunkedUploadState{
		c:                  c,
		ctx:                ctx,
		remotePath:         remotePath,
		r:                  r,
		totalSize:          totalSize,
		createParents:      createParents,
		opts:               opts,
		allowedRoots:       allowedRoots,
		onProgress:         onProgress,
		uploadID:           uploadID,
		overwriteFlag:      boolFlag(opts.overwriteEnabled()),
		hasher:             newTransferHasher(opts.ChecksumAlgorithm),
		effectiveChunkSize: effectiveChunkSize,
		buf:                make([]byte, effectiveChunkSize),
		maxRetries:         max(opts.ChunkMaxRetries, 0),
		baseBackoff:        chunkRetryBaseBackoff(opts),
		canSeek:            canSeek,
	}
	defer func() {
		if u.remoteStarted && !u.committed && !u.opts.DisableAutoAbort {
			u.c.abortUploadBestEffort(u.uploadID, u.allowedRoots)
		}
	}()

	startOffset := int64(0)
	if opts.ResumeOffset > 0 && canSeek {
		var probeErr error
		startOffset, u.probeSupported, probeErr = c.resolveUploadResumeOffset(ctx, uploadID, totalSize, opts, allowedRoots, func() {
			u.retryCount++
			u.reportProgress(u.offset, totalSize, u.chunks, u.totalChunks)
		})
		if probeErr != nil {
			return nil, probeErr
		}
	}
	if err := u.preparePosition(startOffset); err != nil {
		return nil, err
	}
	return u.run()
}

func (u *chunkedUploadState) reportProgress(reportedBytes, reportedTotal int64, doneChunks, allChunks int) {
	if u.onProgress == nil {
		return
	}
	u.onProgress(TransferProgress{
		TransferredBytes: reportedBytes,
		TotalBytes:       reportedTotal,
		CompletedChunks:  doneChunks,
		TotalChunks:      allChunks,
		RetryCount:       u.retryCount,
		ResumedFromBytes: u.resumedFrom,
	})
}

func (u *chunkedUploadState) reportCheckpoint(off int64, doneChunks, allChunks int) {
	if u.opts.OnCheckpoint == nil {
		return
	}
	u.opts.OnCheckpoint(TransferCheckpoint{
		Offset:          off,
		TotalBytes:      u.totalSize,
		ResolvedPath:    u.lastResolved,
		UploadID:        u.uploadID,
		CompletedChunks: doneChunks,
		TotalChunks:     allChunks,
	})
}

func (u *chunkedUploadState) preparePosition(targetOff int64) error {
	pos, seekErr := seekUploadReaderToOffset(u.r, targetOff, u.hasher)
	if seekErr != nil {
		return seekErr
	}
	u.offset = pos
	u.resumedFrom = pos
	if pos > 0 {
		u.remoteStarted = true
		if u.opts.ResumeCompletedChunks > 0 && pos == u.opts.ResumeOffset {
			u.chunks = u.opts.ResumeCompletedChunks
		} else {
			u.chunks = calcTotalChunks(pos, u.effectiveChunkSize)
		}
		if u.totalSize >= 0 {
			u.totalChunks = calcResumedTotalChunks(u.chunks, u.totalSize-pos, u.effectiveChunkSize)
		} else {
			u.totalChunks = u.chunks
		}
		u.reportCheckpoint(u.offset, u.chunks, u.totalChunks)
		u.reportProgress(u.offset, u.totalSize, u.chunks, u.totalChunks)
		return nil
	}
	u.chunks = 0
	u.totalChunks = 0
	if u.totalSize >= 0 {
		u.totalChunks = calcTotalChunks(u.totalSize, u.effectiveChunkSize)
	}
	return nil
}

func (u *chunkedUploadState) readChunk() ([]byte, bool, error) {
	if err := u.ctx.Err(); err != nil {
		return nil, false, err
	}
	n, err := io.ReadFull(u.r, u.buf)
	if errors.Is(err, io.EOF) {
		return nil, true, nil
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		cp := make([]byte, n)
		copy(cp, u.buf[:n])
		return cp, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	cp := make([]byte, n)
	copy(cp, u.buf[:n])
	return cp, false, nil
}

func (u *chunkedUploadState) buildUploadResponse(res map[string]any, receivedBytes int64, sentChunks int, localSum string) (*UploadResponse, error) {
	resolvedPath := stringValue(res, "resolved_path")
	if resolvedPath == "" {
		resolvedPath = u.lastResolved
	}
	if err := checkResolvedAllowedRoots(resolvedPath, u.allowedRoots); err != nil {
		return nil, err
	}
	out := &UploadResponse{
		ResolvedPath:      resolvedPath,
		ReceivedBytes:     receivedBytes,
		ChecksumAlgorithm: u.opts.ChecksumAlgorithm,
		Chunks:            sentChunks,
		ResumedFromBytes:  u.resumedFrom,
		ChunkRetries:      u.retryCount,
	}
	switch u.opts.ChecksumAlgorithm {
	case ChecksumSHA256:
		remoteSha := strings.ToLower(strings.TrimSpace(stringValue(res, "sha256")))
		if remoteSha == "" {
			return nil, &Error{Code: "checksum_mismatch", Message: "remote plugin did not return sha256 digest"}
		}
		if remoteSha != localSum {
			return nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("sha256 mismatch: remote=%s local=%s", remoteSha, localSum)}
		}
		out.SHA256 = remoteSha
		out.Checksum = remoteSha
		out.ChecksumVerified = true
	case ChecksumMD5:
		remoteMd5 := strings.ToLower(strings.TrimSpace(stringValue(res, "md5")))
		if remoteMd5 == "" {
			return nil, &Error{Code: "checksum_mismatch", Message: "remote plugin did not return md5 digest"}
		}
		if remoteMd5 != localSum {
			return nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("md5 mismatch: remote=%s local=%s", remoteMd5, localSum)}
		}
		out.MD5 = remoteMd5
		out.Checksum = remoteMd5
		out.ChecksumVerified = true
	case ChecksumNone:
		out.ChecksumVerified = false
	}
	return out, nil
}

func (u *chunkedUploadState) applyFinalChecksumArgs(args map[string]any) string {
	args["checksum_algo"] = []byte(u.opts.ChecksumAlgorithm)
	if u.hasher == nil {
		return ""
	}
	sum := hex.EncodeToString(u.hasher.Sum(nil))
	switch u.opts.ChecksumAlgorithm {
	case ChecksumSHA256:
		args["expected_sha256"] = []byte(sum)
	case ChecksumMD5:
		args["expected_md5"] = []byte(sum)
	}
	return sum
}

func (u *chunkedUploadState) verifyCommittedAfterDrop(expectedSum string) (map[string]any, bool) {
	if u.opts.ChecksumAlgorithm == ChecksumNone || expectedSum == "" {
		return nil, false
	}
	hashResp, hashErr := u.c.HashFileContext(u.ctx, u.remotePath, u.opts.ChecksumAlgorithm, u.allowedRoots)
	if hashErr != nil || hashResp == nil {
		return nil, false
	}
	if u.opts.ChecksumAlgorithm == ChecksumSHA256 && hashResp.SHA256 == expectedSum {
		return map[string]any{
			"ok":            "1",
			"resolved_path": hashResp.ResolvedPath,
			"sha256":        hashResp.SHA256,
		}, true
	}
	if u.opts.ChecksumAlgorithm == ChecksumMD5 && hashResp.MD5 == expectedSum {
		return map[string]any{
			"ok":            "1",
			"resolved_path": hashResp.ResolvedPath,
			"md5":           hashResp.MD5,
		}, true
	}
	return nil, false
}

func (u *chunkedUploadState) sendUploadFrame(frameOffset int64, frameChunk []byte, isLastFrame bool, timeoutMS uint32) (map[string]any, string, bool, int64, error) {
	curOffset := frameOffset
	curChunk := frameChunk
	wantAfter := frameOffset + int64(len(frameChunk))
	var localSum string
	var lastErr error

	for attempt := 0; attempt <= u.maxRetries; attempt++ {
		args := map[string]any{
			"action":         []byte("upload"),
			"path":           []byte(u.remotePath),
			"upload_id":      []byte(u.uploadID),
			"offset":         []byte(strconv.FormatInt(curOffset, 10)),
			"chunk":          curChunk,
			"is_last":        boolFlag(isLastFrame),
			"create_parents": boolFlag(u.createParents),
			"overwrite":      u.overwriteFlag,
		}
		if isLastFrame {
			localSum = u.applyFinalChecksumArgs(args)
		}
		u.remoteStarted = true
		res, err := u.c.execContextWithTimeout(u.ctx, args, u.allowedRoots, timeoutMS)
		if err == nil {
			if rp := stringValue(res, "resolved_path"); rp != "" {
				u.lastResolved = rp
			}
			return res, localSum, false, 0, nil
		}
		lastErr = err

		// Legacy plugin without probe support: realign once on initial resumed chunk mismatch.
		if attempt == 0 && !u.probeSupported && !u.realignedOnce && u.canSeek && u.resumedFrom > 0 && curOffset == u.resumedFrom {
			if fsErr, ok := errors.AsType[*Error](err); ok && fsErr.Code == "invalid_range" {
				if expOff, ok := parseExpectedUploadOffset(err); ok && expOff > 0 && (u.totalSize < 0 || expOff <= u.totalSize) {
					return nil, localSum, true, expOff, nil
				}
				return nil, localSum, true, 0, nil
			}
		}

		// If a retry hits invalid_range after a dropped response on an older plugin, detect already-persisted bytes.
		if attempt > 0 {
			if expOff, ok := parseExpectedUploadOffset(err); ok && expOff == wantAfter {
				if !isLastFrame {
					return map[string]any{"ok": "1", "resolved_path": u.lastResolved}, localSum, false, 0, nil
				}
				if len(curChunk) > 0 {
					curOffset = wantAfter
					curChunk = []byte{}
					continue
				}
			}
		}

		if !isRetryableChunkError(u.ctx, err) || attempt >= u.maxRetries {
			return nil, localSum, false, 0, err
		}

		u.retryCount++
		u.reportProgress(u.offset, u.totalSize, u.chunks, u.totalChunks)
		if waitErr := waitChunkRetryBackoff(u.ctx, u.baseBackoff, attempt); waitErr != nil {
			return nil, localSum, false, 0, waitErr
		}

		// Probe remote staging file before resending so a dropped response does not duplicate bytes.
		if len(curChunk) > 0 || isLastFrame {
			probe, pErr := u.c.QueryUploadOffsetContext(u.ctx, u.uploadID, u.allowedRoots)
			if pErr == nil && probe != nil && probe.Supported {
				u.probeSupported = true
				if probe.Exists && probe.ReceivedBytes == wantAfter {
					if !isLastFrame {
						return map[string]any{"ok": "1", "resolved_path": u.lastResolved}, localSum, false, 0, nil
					}
					if len(curChunk) > 0 {
						curOffset = wantAfter
						curChunk = []byte{}
					}
					continue
				}
				if !probe.Exists && isLastFrame {
					if verifiedRes, ok := u.verifyCommittedAfterDrop(localSum); ok {
						return verifiedRes, localSum, false, 0, nil
					}
					if curOffset > 0 {
						return nil, localSum, false, 0, lastErr
					}
				}
				if probe.Exists && probe.ReceivedBytes != curOffset && curOffset > 0 {
					return nil, localSum, false, 0, lastErr
				}
				if !probe.Exists && curOffset > 0 {
					return nil, localSum, false, 0, lastErr
				}
			}
		}
	}
	return nil, localSum, false, 0, lastErr
}

func (u *chunkedUploadState) run() (*UploadResponse, error) {
	var lastRes map[string]any
	var finalLocalSum string

	for {
		cur, eof, err := u.readChunk()
		if err != nil {
			return nil, err
		}
		if cur == nil && eof {
			if err := u.ctx.Err(); err != nil {
				return nil, err
			}
			res, localSum, needRealign, realignOff, err := u.sendUploadFrame(u.offset, []byte{}, true, session.MaxTimeoutMS)
			if needRealign && !u.realignedOnce {
				u.realignedOnce = true
				if posErr := u.preparePosition(realignOff); posErr != nil {
					return nil, posErr
				}
				continue
			}
			if err != nil {
				return nil, err
			}
			u.committed = true
			if u.chunks == 0 {
				u.chunks = 1
			}
			u.reportCheckpoint(u.offset, u.chunks, u.chunks)
			u.reportProgress(u.offset, u.offset, u.chunks, u.chunks)
			return u.buildUploadResponse(res, u.offset, u.chunks, localSum)
		}

		for {
			if err := u.ctx.Err(); err != nil {
				return nil, err
			}
			var next []byte
			var nextEOF bool
			if !eof {
				next, nextEOF, err = u.readChunk()
				if err != nil {
					return nil, err
				}
			} else {
				nextEOF = true
			}
			isLast := (next == nil && nextEOF)
			if u.hasher != nil {
				u.hasher.Write(cur)
			}

			// Separate final checksum+commit into a dedicated frame for large files so chunk transfer time
			// does not eat into the remote hashing and cross-device commit timeout budget.
			separateFinalize := isLast && u.offset >= largeTransferSeparateHashThreshold
			timeoutMS := uint32(25000)
			if isLast && !separateFinalize {
				timeoutMS = session.MaxTimeoutMS
			}
			res, localSum, needRealign, realignOff, err := u.sendUploadFrame(u.offset, cur, isLast && !separateFinalize, timeoutMS)
			if needRealign && !u.realignedOnce {
				u.realignedOnce = true
				if posErr := u.preparePosition(realignOff); posErr != nil {
					return nil, posErr
				}
				break
			}
			if err != nil {
				return nil, err
			}
			if err := checkResolvedAllowedRoots(stringValue(res, "resolved_path"), u.allowedRoots); err != nil {
				return nil, err
			}
			if isLast && !separateFinalize {
				finalLocalSum = localSum
			}
			u.offset += int64(len(cur))
			u.chunks++
			lastRes = res
			u.reportCheckpoint(u.offset, u.chunks, max(u.totalChunks, u.chunks))

			if separateFinalize {
				finRes, finSum, _, _, err := u.sendUploadFrame(u.offset, []byte{}, true, session.MaxTimeoutMS)
				if err != nil {
					return nil, err
				}
				finalLocalSum = finSum
				lastRes = finRes
			}
			if isLast {
				u.committed = true
			}
			reportedTotal := u.totalSize
			reportedChunks := u.totalChunks
			if isLast {
				reportedTotal = u.offset
				reportedChunks = u.chunks
			} else if reportedChunks < u.chunks {
				reportedChunks = u.chunks
			}
			u.reportProgress(u.offset, reportedTotal, u.chunks, reportedChunks)
			if isLast {
				return u.buildUploadResponse(lastRes, u.offset, u.chunks, finalLocalSum)
			}
			cur = next
			eof = nextEOF
		}
	}
}

func (c *Client) UploadFileContext(ctx context.Context, remotePath, localPath string, createParents bool, chunkSize int, allowedRoots []string, onProgress func(TransferProgress)) (*UploadResponse, error) {
	return c.UploadFileWithOptionsContext(ctx, remotePath, localPath, createParents, TransferOptions{
		ChunkSize:         chunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
		ChunkMaxRetries:   DefaultChunkMaxRetries,
	}, allowedRoots, onProgress)
}

func (c *Client) UploadFileWithOptionsContext(ctx context.Context, remotePath, localPath string, createParents bool, opts TransferOptions, allowedRoots []string, onProgress func(TransferProgress)) (*UploadResponse, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return c.UploadReaderWithOptionsContext(ctx, remotePath, f, fi.Size(), createParents, opts, allowedRoots, onProgress)
}
