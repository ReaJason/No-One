package fsmanager

import (
	"context"
	"encoding"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/session"
)

func (c *Client) UploadReaderContext(ctx context.Context, remotePath string, r io.Reader, totalSize int64, createParents bool, chunkSize int, allowedRoots []string, onProgress func(TransferProgress)) (*UploadResponse, error) {
	return c.UploadReaderWithOptionsContext(ctx, remotePath, r, totalSize, createParents, TransferOptions{
		ChunkSize:         chunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
		ChunkMaxRetries:   DefaultChunkMaxRetries,
	}, allowedRoots, onProgress)
}

func (c *Client) resolveUploadResumeOffset(ctx context.Context, uploadID, remotePath string, totalSize int64, opts TransferOptions, allowedRoots []string, onRetry func()) (int64, bool, string, error) {
	if opts.ResumeOffset <= 0 {
		return 0, false, "", nil
	}
	maxRetries := max(opts.ChunkMaxRetries, 0)
	var probe *UploadProbeResult
	var err error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		probe, err = c.QueryUploadOffsetWithOptionsContext(ctx, uploadID, remotePath, opts, allowedRoots)
		if err == nil {
			break
		}
		if !isRetryableChunkError(ctx, err) || attempt >= maxRetries {
			return 0, false, "", err
		}
		if onRetry != nil {
			onRetry()
		}
		if waitErr := waitChunkRetryBackoffWithOptions(ctx, opts, attempt); waitErr != nil {
			return 0, false, "", waitErr
		}
	}
	if probe != nil && probe.Supported {
		if probe.Exists && probe.ReceivedBytes > 0 && (totalSize < 0 || probe.ReceivedBytes <= totalSize) {
			return probe.ReceivedBytes, true, probe.NodeID, nil
		}
		return 0, true, probe.NodeID, nil
	}
	if probe == nil || !probe.LegacyStrictOffset {
		return 0, false, "", nil
	}
	if totalSize >= 0 && opts.ResumeOffset > totalSize {
		return 0, false, "", nil
	}
	return opts.ResumeOffset, false, "", nil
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
	frameCap           int
	adaptiveCap        int
	adaptiveDowngrade  bool
	maxRetries         int
	maxAffinityRetries int
	canSeek            bool
	probeSupported     bool
	realignedOnce      bool
	expectedNodeID     string
	startedAt          time.Time

	pending                []byte
	readerEOF              bool
	offset                 int64
	resumedFrom            int64
	chunks                 int
	totalChunks            int
	retryCount             int
	nodeAffinityMismatches int
	remoteStarted          bool
	committed              bool
	lastResolved           string
}

func (c *Client) uploadDirectUnary(ctx context.Context, remotePath string, r io.Reader, totalSize int64, createParents bool, opts TransferOptions, allowedRoots []string, onProgress func(TransferProgress)) (*UploadResponse, error) {
	delayMS, err := waitChunkJitterDelay(ctx, opts)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	data, err := io.ReadAll(io.LimitReader(r, int64(MaxWriteBytes)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxWriteBytes {
		return nil, &Error{Code: "payload_too_large", Message: "direct upload exceeds 512 KiB"}
	}
	writeResp, err := c.WriteContext(ctx, WriteRequest{
		Path:          remotePath,
		Content:       data,
		CreateParents: createParents,
		Overwrite:     opts.overwriteEnabled(),
		AllowedRoots:  allowedRoots,
	})
	if err != nil {
		return nil, err
	}
	resolved := writeResp.ResolvedPath
	if resolved == "" {
		resolved = remotePath
	}
	if opts.PreserveMtime && opts.SourceMtime > 0 && opts.SourceMtime <= MaxUnixTimestampSeconds {
		mt := opts.SourceMtime
		_, _ = c.SetAttributesContext(ctx, SetAttributesRequest{
			Path:         resolved,
			Mtime:        &mt,
			AllowedRoots: allowedRoots,
		})
	}
	out := &UploadResponse{
		ResolvedPath:       resolved,
		ReceivedBytes:      int64(len(data)),
		ChecksumAlgorithm:  opts.ChecksumAlgorithm,
		Chunks:             1,
		EffectiveChunkSize: len(data),
	}
	if opts.ChecksumAlgorithm != ChecksumNone {
		h := newTransferHasher(opts.ChecksumAlgorithm)
		_, _ = h.Write(data)
		localSum := hex.EncodeToString(h.Sum(nil))
		hashResp, hashErr := c.hashFileContextWithOptions(ctx, resolved, opts.ChecksumAlgorithm, allowedRoots, opts.EffectiveForceUnary())
		if hashErr != nil {
			return nil, hashErr
		}
		switch opts.ChecksumAlgorithm {
		case ChecksumSHA256:
			if hashResp.SHA256 != localSum {
				return nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("sha256 mismatch: remote=%s local=%s", hashResp.SHA256, localSum)}
			}
			out.SHA256 = hashResp.SHA256
			out.Checksum = hashResp.SHA256
			out.ChecksumVerified = true
		case ChecksumMD5:
			if hashResp.MD5 != localSum {
				return nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("md5 mismatch: remote=%s local=%s", hashResp.MD5, localSum)}
			}
			out.MD5 = hashResp.MD5
			out.Checksum = hashResp.MD5
			out.ChecksumVerified = true
		}
	}
	if opts.OnChunkEvent != nil {
		opts.OnChunkEvent(TransferChunkEvent{
			Index:            1,
			Offset:           0,
			Size:             len(data),
			TransferredBytes: int64(len(data)),
			DelayMS:          delayMS,
			DurationMS:       int(time.Since(started).Milliseconds()),
			Status:           "ok",
			Message:          "direct single-request upload",
		})
	}
	if onProgress != nil {
		onProgress(TransferProgress{
			TransferredBytes: int64(len(data)),
			TotalBytes:       max(totalSize, int64(len(data))),
			CompletedChunks:  1,
			TotalChunks:      1,
		})
	}
	return out, nil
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
	if opts.DirectTransferThresholdBytes > 0 &&
		totalSize >= 0 &&
		totalSize <= int64(min(opts.DirectTransferThresholdBytes, MaxWriteBytes)) &&
		opts.ResumeOffset <= 0 {
		return c.uploadDirectUnary(ctx, remotePath, r, totalSize, createParents, opts, allowedRoots, onProgress)
	}
	if !opts.EffectiveForceUnary() && !createParents && opts.ResumeOffset <= 0 {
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
	uploadCtx := carrier.WithRequestClass(ctx, carrier.RequestClassUpload)
	if opts.EffectivePinUploadEndpoint() {
		uploadCtx = carrier.WithRouteAffinityKey(uploadCtx, uploadID)
	}
	frameCap := c.effectiveUploadChunkSize(opts.EffectiveMaxChunkBytes())
	_, canSeek := r.(io.ReadSeeker)
	u := &chunkedUploadState{
		c:                  c,
		ctx:                uploadCtx,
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
		frameCap:           frameCap,
		adaptiveCap:        frameCap,
		adaptiveDowngrade:  opts.EffectiveAdaptiveDowngrade(),
		maxRetries:         max(opts.ChunkMaxRetries, 0),
		maxAffinityRetries: opts.EffectiveNodeAffinityRetries(),
		canSeek:            canSeek,
		startedAt:          time.Now(),
	}
	defer func() {
		if u.remoteStarted && !u.committed && !u.opts.DisableAutoAbort {
			u.c.abortUploadBestEffortWithOptions(u.uploadID, u.remotePath, u.opts, u.allowedRoots)
		}
	}()

	startOffset := int64(0)
	if opts.ResumeOffset > 0 && canSeek {
		var probeErr error
		startOffset, u.probeSupported, u.expectedNodeID, probeErr = c.resolveUploadResumeOffset(uploadCtx, uploadID, remotePath, totalSize, opts, allowedRoots, func() {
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

func (u *chunkedUploadState) nominalChunkSize() int {
	if u.opts.RandomChunkSize {
		avg := (u.opts.MinChunkSizeBytes + u.opts.MaxChunkSizeBytes) / 2
		return max(min(avg, u.adaptiveCap), MinChunkSize)
	}
	return max(min(u.opts.ChunkSize, u.adaptiveCap), MinChunkSize)
}

func (u *chunkedUploadState) emitChunkEvent(ev TransferChunkEvent) {
	if u.opts.OnChunkEvent != nil {
		u.opts.OnChunkEvent(ev)
	}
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
	u.pending = nil
	u.readerEOF = false
	u.offset = pos
	u.resumedFrom = pos
	nominal := u.nominalChunkSize()
	if pos > 0 {
		u.remoteStarted = true
		if u.opts.ResumeCompletedChunks > 0 && pos == u.opts.ResumeOffset {
			u.chunks = u.opts.ResumeCompletedChunks
		} else {
			u.chunks = calcTotalChunks(pos, nominal)
		}
		if u.totalSize >= 0 {
			u.totalChunks = calcResumedTotalChunks(u.chunks, u.totalSize-pos, nominal)
		} else {
			u.totalChunks = u.chunks
		}
		u.reportCheckpoint(u.offset, u.chunks, u.totalChunks)
		u.reportProgress(u.offset, u.totalSize, u.chunks, u.totalChunks)
		u.emitChunkEvent(TransferChunkEvent{
			Index:            u.chunks,
			Offset:           pos,
			Size:             0,
			TransferredBytes: pos,
			Status:           "resumed",
			Message:          fmt.Sprintf("resumed upload from offset %d", pos),
		})
		return nil
	}
	u.chunks = 0
	u.totalChunks = 0
	if u.totalSize >= 0 {
		u.totalChunks = calcTotalChunks(u.totalSize, nominal)
	}
	return nil
}

func (u *chunkedUploadState) ensurePending(want int) error {
	for len(u.pending) < want && !u.readerEOF {
		if err := u.ctx.Err(); err != nil {
			return err
		}
		need := want - len(u.pending)
		tmp := make([]byte, need)
		n, err := io.ReadFull(u.r, tmp)
		if n > 0 {
			u.pending = append(u.pending, tmp[:n]...)
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			u.readerEOF = true
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (u *chunkedUploadState) nextChunkCandidate() ([]byte, bool, error) {
	want := pickNextChunkSize(u.opts, u.adaptiveCap, u.frameCap)
	// Read one extra byte to know deterministically whether EOF has been reached.
	if err := u.ensurePending(want + 1); err != nil {
		return nil, false, err
	}
	if len(u.pending) == 0 {
		return nil, true, nil
	}
	take := min(want, len(u.pending))
	chunk := make([]byte, take)
	copy(chunk, u.pending[:take])
	u.pending = u.pending[take:]
	isLast := len(u.pending) == 0 && u.readerEOF
	return chunk, isLast, nil
}

func (u *chunkedUploadState) pushBackPending(data []byte) {
	if len(data) == 0 {
		return
	}
	combined := make([]byte, len(data)+len(u.pending))
	copy(combined, data)
	copy(combined[len(data):], u.pending)
	u.pending = combined
}

func (u *chunkedUploadState) previewFinalHash(chunk []byte) string {
	if u.hasher == nil {
		return ""
	}
	if marshaler, ok := u.hasher.(encoding.BinaryMarshaler); ok {
		if state, err := marshaler.MarshalBinary(); err == nil {
			clone := newTransferHasher(u.opts.ChecksumAlgorithm)
			if unmarshaler, ok2 := clone.(encoding.BinaryUnmarshaler); ok2 && unmarshaler.UnmarshalBinary(state) == nil {
				if len(chunk) > 0 {
					_, _ = clone.Write(chunk)
				}
				return hex.EncodeToString(clone.Sum(nil))
			}
		}
	}
	if len(chunk) > 0 {
		_, _ = u.hasher.Write(chunk)
	}
	return hex.EncodeToString(u.hasher.Sum(nil))
}

func (u *chunkedUploadState) buildUploadResponse(res map[string]any, receivedBytes int64, sentChunks int, localSum string) (*UploadResponse, error) {
	resolvedPath := stringValue(res, "resolved_path")
	if resolvedPath == "" {
		resolvedPath = u.lastResolved
	}
	if err := checkResolvedAllowedRoots(resolvedPath, u.allowedRoots); err != nil {
		return nil, err
	}
	if u.opts.PreserveMtime && u.opts.SourceMtime > 0 && u.opts.SourceMtime <= MaxUnixTimestampSeconds && stringValue(res, "mtime") == "" && resolvedPath != "" {
		mt := u.opts.SourceMtime
		_, _ = u.c.SetAttributesContext(u.ctx, SetAttributesRequest{
			Path:         resolvedPath,
			Mtime:        &mt,
			AllowedRoots: u.allowedRoots,
		})
	}
	out := &UploadResponse{
		ResolvedPath:           resolvedPath,
		ReceivedBytes:          receivedBytes,
		ChecksumAlgorithm:      u.opts.ChecksumAlgorithm,
		Chunks:                 sentChunks,
		ResumedFromBytes:       u.resumedFrom,
		ChunkRetries:           u.retryCount,
		NodeAffinityMismatches: u.nodeAffinityMismatches,
		EffectiveChunkSize:     u.adaptiveCap,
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

func (u *chunkedUploadState) applyFinalChecksumArgs(args map[string]any, chunk []byte) string {
	args["checksum_algo"] = []byte(u.opts.ChecksumAlgorithm)
	if u.hasher == nil {
		return ""
	}
	sum := u.previewFinalHash(chunk)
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
	hashResp, hashErr := u.c.hashFileContextWithOptions(u.ctx, u.remotePath, u.opts.ChecksumAlgorithm, u.allowedRoots, u.opts.EffectiveForceUnary())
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

func isUploadNodeAffinityMismatch(err error, curOffset int64) bool {
	fsErr, ok := errors.AsType[*Error](err)
	if !ok {
		return false
	}
	if fsErr.Code == "node_mismatch" {
		return true
	}
	if curOffset > 0 && fsErr.Code == "invalid_range" && strings.Contains(strings.ToLower(fsErr.Message), "upload session not found") {
		return true
	}
	return false
}

type uploadFrameOutcome struct {
	res          map[string]any
	localSum     string
	needRealign  bool
	realignOff   int64
	downgradedTo int
	delayMS      int
	durationMS   int
	attempts     int
}

func (u *chunkedUploadState) execUploadAttempt(args map[string]any, timeoutMS uint32) (map[string]any, error) {
	callCtx := u.ctx
	var cancel context.CancelFunc
	if u.opts.ChunkTimeoutMS > 0 && timeoutMS < session.MaxTimeoutMS {
		callCtx, cancel = context.WithTimeout(u.ctx, time.Duration(timeoutMS)*time.Millisecond+2*time.Second)
		defer cancel()
	}
	return u.c.execContextWithOptions(callCtx, args, u.allowedRoots, timeoutMS, u.opts.EffectiveForceUnary())
}

func (u *chunkedUploadState) sendUploadFrame(chunkIndex int, frameOffset int64, frameChunk []byte, isLastFrame bool, timeoutMS uint32) (uploadFrameOutcome, error) {
	curOffset := frameOffset
	curChunk := frameChunk
	wantAfter := frameOffset + int64(len(frameChunk))
	var localSum string
	var lastErr error
	affinityAttempts := 0
	delayMS, delayErr := waitChunkJitterDelay(u.ctx, u.opts)
	if delayErr != nil {
		return uploadFrameOutcome{}, delayErr
	}
	frameStart := time.Now()
	chunkMD5 := ""
	if u.opts.VerifyPerChunk {
		chunkMD5 = computeChunkMD5Hex(curChunk)
	}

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
		applyRemoteStagingArgs(args, u.remotePath, u.opts)
		if u.expectedNodeID != "" && curOffset > 0 {
			args["expected_node_id"] = []byte(u.expectedNodeID)
		}
		if u.opts.VerifyPerChunk {
			args["chunk_len"] = []byte(strconv.Itoa(len(curChunk)))
			args["chunk_md5"] = []byte(chunkMD5)
		}
		if isLastFrame {
			localSum = u.applyFinalChecksumArgs(args, frameChunk)
			if u.opts.PreserveMtime && u.opts.SourceMtime > 0 && u.opts.SourceMtime <= MaxUnixTimestampSeconds {
				args["mtime"] = []byte(strconv.FormatInt(u.opts.SourceMtime, 10))
			}
		}
		u.remoteStarted = true
		res, err := u.execUploadAttempt(args, timeoutMS)
		if err == nil {
			if rp := stringValue(res, "resolved_path"); rp != "" {
				u.lastResolved = rp
			}
			if nid := strings.TrimSpace(stringValue(res, "node_id")); nid != "" && u.expectedNodeID == "" {
				u.expectedNodeID = nid
			}
			if !isLastFrame && u.opts.VerifyPerChunk {
				if rawRecv := strings.TrimSpace(stringValue(res, "received_bytes")); rawRecv != "" {
					if recvN, parseErr := strconv.ParseInt(rawRecv, 10, 64); parseErr == nil && recvN != wantAfter {
						err = &Error{
							Code:    "chunk_corrupted",
							Message: fmt.Sprintf("received_bytes mismatch: expected %d, got %d", wantAfter, recvN),
						}
					}
				}
			}
		}
		if err == nil {
			return uploadFrameOutcome{
				res:        res,
				localSum:   localSum,
				delayMS:    delayMS,
				durationMS: int(time.Since(frameStart).Milliseconds()),
				attempts:   attempt + 1,
			}, nil
		}
		lastErr = err

		// Legacy plugin without probe support: realign once on initial resumed chunk mismatch.
		if attempt == 0 && !u.probeSupported && !u.realignedOnce && u.canSeek && u.resumedFrom > 0 && curOffset == u.resumedFrom {
			if fsErr, ok := errors.AsType[*Error](err); ok && fsErr.Code == "invalid_range" {
				if expOff, ok := parseExpectedUploadOffset(err); ok && expOff > 0 && (u.totalSize < 0 || expOff <= u.totalSize) {
					return uploadFrameOutcome{needRealign: true, realignOff: expOff}, nil
				}
				return uploadFrameOutcome{needRealign: true, realignOff: 0}, nil
			}
		}

		// Load-balanced cluster node affinity retry (dedicated budget, does not burn chunkMaxRetries).
		if u.maxAffinityRetries > 0 && isUploadNodeAffinityMismatch(err, curOffset) && affinityAttempts < u.maxAffinityRetries {
			affinityAttempts++
			u.nodeAffinityMismatches++
			u.emitChunkEvent(TransferChunkEvent{
				Index:            chunkIndex,
				Offset:           curOffset,
				Size:             len(curChunk),
				TransferredBytes: u.offset,
				Attempt:          affinityAttempts,
				Status:           "node_mismatch",
				Message:          err.Error(),
			})
			if waitErr := waitShortAffinityJitter(u.ctx); waitErr != nil {
				return uploadFrameOutcome{}, waitErr
			}
			attempt--
			continue
		}

		// Adaptive upload chunk downgrade on payload_too_large / 413 / timeout.
		minFloor := max(MinChunkSize, MinAdaptiveChunkBytes)
		if u.adaptiveDowngrade && len(curChunk) > minFloor && shouldDowngradeDownloadChunkSize(err) && u.ctx.Err() == nil {
			nextCap := max(len(curChunk)/2, minFloor)
			if len(curChunk) > DefaultChunkSize {
				nextCap = DefaultChunkSize
			}
			u.adaptiveCap = nextCap
			u.emitChunkEvent(TransferChunkEvent{
				Index:            chunkIndex,
				Offset:           curOffset,
				Size:             len(curChunk),
				TransferredBytes: u.offset,
				Attempt:          attempt + 1,
				Status:           "downgraded",
				Message:          fmt.Sprintf("downgraded upload chunk size to %d bytes after %v", nextCap, err),
			})
			return uploadFrameOutcome{downgradedTo: nextCap}, nil
		}

		// If a retry hits invalid_range after a dropped response on an older plugin, detect already-persisted bytes.
		if attempt > 0 {
			if expOff, ok := parseExpectedUploadOffset(err); ok && expOff == wantAfter {
				if !isLastFrame {
					return uploadFrameOutcome{
						res:        map[string]any{"ok": "1", "resolved_path": u.lastResolved},
						localSum:   localSum,
						delayMS:    delayMS,
						durationMS: int(time.Since(frameStart).Milliseconds()),
						attempts:   attempt + 1,
					}, nil
				}
				if len(curChunk) > 0 {
					curOffset = wantAfter
					curChunk = []byte{}
					chunkMD5 = computeChunkMD5Hex(curChunk)
					continue
				}
			}
		}

		if !isRetryableChunkError(u.ctx, err) || attempt >= u.maxRetries {
			u.emitChunkEvent(TransferChunkEvent{
				Index:            chunkIndex,
				Offset:           curOffset,
				Size:             len(curChunk),
				TransferredBytes: u.offset,
				Attempt:          attempt + 1,
				Status:           "failed",
				Message:          err.Error(),
			})
			return uploadFrameOutcome{}, err
		}

		evStatus := "retry"
		if fsErr, ok := errors.AsType[*Error](err); ok && fsErr.Code == "chunk_corrupted" {
			evStatus = "checksum_error"
		}
		u.retryCount++
		u.emitChunkEvent(TransferChunkEvent{
			Index:            chunkIndex,
			Offset:           curOffset,
			Size:             len(curChunk),
			TransferredBytes: u.offset,
			Attempt:          attempt + 1,
			Status:           evStatus,
			Message:          err.Error(),
		})
		u.reportProgress(u.offset, u.totalSize, u.chunks, u.totalChunks)
		if waitErr := waitChunkRetryBackoffWithOptions(u.ctx, u.opts, attempt); waitErr != nil {
			return uploadFrameOutcome{}, waitErr
		}

		// Probe remote staging file before resending so a dropped response does not duplicate bytes.
		if len(curChunk) > 0 || isLastFrame {
			probe, pErr := u.c.QueryUploadOffsetWithOptionsContext(u.ctx, u.uploadID, u.remotePath, u.opts, u.allowedRoots)
			if pErr == nil && probe != nil && probe.Supported {
				u.probeSupported = true
				if probe.Exists && probe.ReceivedBytes == wantAfter {
					if !isLastFrame {
						return uploadFrameOutcome{
							res:        map[string]any{"ok": "1", "resolved_path": u.lastResolved},
							localSum:   localSum,
							delayMS:    delayMS,
							durationMS: int(time.Since(frameStart).Milliseconds()),
							attempts:   attempt + 1,
						}, nil
					}
					if len(curChunk) > 0 {
						curOffset = wantAfter
						curChunk = []byte{}
						chunkMD5 = computeChunkMD5Hex(curChunk)
					}
					continue
				}
				if !probe.Exists && isLastFrame {
					if verifiedRes, ok := u.verifyCommittedAfterDrop(localSum); ok {
						return uploadFrameOutcome{
							res:        verifiedRes,
							localSum:   localSum,
							delayMS:    delayMS,
							durationMS: int(time.Since(frameStart).Milliseconds()),
							attempts:   attempt + 1,
						}, nil
					}
					if curOffset > 0 {
						return uploadFrameOutcome{}, lastErr
					}
				}
				if probe.Exists && probe.ReceivedBytes != curOffset && curOffset > 0 {
					return uploadFrameOutcome{}, lastErr
				}
				if !probe.Exists && curOffset > 0 {
					return uploadFrameOutcome{}, lastErr
				}
			}
		}
	}
	return uploadFrameOutcome{}, lastErr
}

func (u *chunkedUploadState) run() (*UploadResponse, error) {
	separateThreshold := u.opts.EffectiveSeparateHashThresholdBytes()
	chunkTimeout := u.opts.EffectiveChunkTimeoutMS()

	for {
		if err := u.ctx.Err(); err != nil {
			return nil, err
		}
		cur, isLast, err := u.nextChunkCandidate()
		if err != nil {
			return nil, err
		}
		if cur == nil && isLast {
			out, err := u.sendUploadFrame(u.chunks+1, u.offset, []byte{}, true, session.MaxTimeoutMS)
			if out.needRealign && !u.realignedOnce {
				u.realignedOnce = true
				if posErr := u.preparePosition(out.realignOff); posErr != nil {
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
			u.emitChunkEvent(TransferChunkEvent{
				Index:            u.chunks,
				Offset:           u.offset,
				Size:             0,
				TransferredBytes: u.offset,
				DelayMS:          out.delayMS,
				DurationMS:       out.durationMS,
				Attempt:          out.attempts,
				Status:           "ok",
			})
			return u.buildUploadResponse(out.res, u.offset, u.chunks, out.localSum)
		}

		// Separate final checksum+commit into a dedicated frame for large files so chunk transfer time
		// does not eat into the remote hashing and cross-device commit timeout budget.
		separateFinalize := isLast && u.offset >= separateThreshold
		timeoutMS := chunkTimeout
		if isLast && !separateFinalize {
			timeoutMS = session.MaxTimeoutMS
		}
		chunkIdx := u.chunks + 1
		out, err := u.sendUploadFrame(chunkIdx, u.offset, cur, isLast && !separateFinalize, timeoutMS)
		if out.needRealign && !u.realignedOnce {
			u.realignedOnce = true
			if posErr := u.preparePosition(out.realignOff); posErr != nil {
				return nil, posErr
			}
			continue
		}
		if out.downgradedTo > 0 {
			u.pushBackPending(cur)
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := checkResolvedAllowedRoots(stringValue(out.res, "resolved_path"), u.allowedRoots); err != nil {
			return nil, err
		}
		if u.hasher != nil {
			_, _ = u.hasher.Write(cur)
		}
		finalLocalSum := out.localSum
		lastRes := out.res
		u.offset += int64(len(cur))
		u.chunks++

		if u.totalSize >= 0 {
			u.totalChunks = max(calcResumedTotalChunks(u.chunks, u.totalSize-u.offset, u.nominalChunkSize()), u.chunks)
		} else if u.totalChunks < u.chunks {
			u.totalChunks = u.chunks
		}
		u.reportCheckpoint(u.offset, u.chunks, u.totalChunks)
		u.emitChunkEvent(TransferChunkEvent{
			Index:            u.chunks,
			Offset:           u.offset - int64(len(cur)),
			Size:             len(cur),
			TransferredBytes: u.offset,
			DelayMS:          out.delayMS,
			DurationMS:       out.durationMS,
			Attempt:          out.attempts,
			Status:           "ok",
		})

		if separateFinalize {
			finOut, finErr := u.sendUploadFrame(u.chunks, u.offset, []byte{}, true, session.MaxTimeoutMS)
			if finErr != nil {
				return nil, finErr
			}
			finalLocalSum = finOut.localSum
			lastRes = finOut.res
		}
		if isLast {
			u.committed = true
		}
		reportedTotal := u.totalSize
		reportedChunks := u.totalChunks
		if isLast {
			reportedTotal = u.offset
			reportedChunks = u.chunks
		}
		u.reportProgress(u.offset, reportedTotal, u.chunks, reportedChunks)
		if isLast {
			return u.buildUploadResponse(lastRes, u.offset, u.chunks, finalLocalSum)
		}
		if rateErr := throttleTransferRate(u.ctx, u.startedAt, u.offset-u.resumedFrom, u.opts.MaxRateKiBps); rateErr != nil {
			return nil, rateErr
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
	if opts.PreserveMtime && opts.SourceMtime <= 0 {
		opts.SourceMtime = fi.ModTime().Unix()
	}
	return c.UploadReaderWithOptionsContext(ctx, remotePath, f, fi.Size(), createParents, opts, allowedRoots, onProgress)
}
