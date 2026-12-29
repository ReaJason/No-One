package fsmanager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/session"
)

type remoteFileStat struct {
	resolvedPath string
	fileSize     int64
	mtime        int64
	fileType     string
}

func (c *Client) statRemoteFileForStream(ctx context.Context, remotePath string, allowedRoots []string) (*remoteFileStat, error) {
	callCtx := ctx
	var cancel context.CancelFunc
	if c.chunkTimeout > 0 {
		callCtx, cancel = context.WithTimeout(ctx, c.chunkTimeout)
		defer cancel()
	}
	args := map[string]any{
		"path":   remotePath,
		"action": "stat",
	}
	if len(allowedRoots) > 0 {
		roots := make([]any, len(allowedRoots))
		for i, r := range allowedRoots {
			roots[i] = r
		}
		args["allowed_roots"] = roots
	}
	res, err := c.pc.CallAPI(callCtx, "fs.stat_read", args)
	if err != nil {
		return nil, err
	}
	resolved := stringValue(res, "resolved_path")
	if resolved == "" {
		resolved = stringValue(res, "path")
	}
	fSize, sizeErr := strconv.ParseInt(strings.TrimSpace(stringValue(res, "file_size")), 10, 64)
	if sizeErr != nil || fSize < 0 {
		return nil, &Error{Code: "io_error", Message: "remote stat returned invalid file_size"}
	}
	fMtime, mtimeErr := strconv.ParseInt(strings.TrimSpace(stringValue(res, "mtime")), 10, 64)
	if mtimeErr != nil {
		return nil, &Error{Code: "io_error", Message: "remote stat returned invalid mtime"}
	}
	return &remoteFileStat{
		resolvedPath: resolved,
		fileSize:     fSize,
		mtime:        fMtime,
		fileType:     strings.ToLower(strings.TrimSpace(stringValue(res, "type"))),
	}, nil
}

const (
	httpDuplexSlowFallbackMinFileSize = 1 << 20
	httpDuplexFirstChunkProbeTimeout  = 5 * time.Second
	httpDuplexFirstChunkSlowThreshold = 3 * time.Second
)

func isStreamTransportFallbackError(err error) bool {
	if err == nil {
		return false
	}
	if resetErr, ok := errors.AsType[*mux.StreamResetError](err); ok {
		switch resetErr.Code {
		case "stream_unsupported", "plugin_not_staged", "unsupported_stream", "tunnel_unsupported":
			return true
		default:
			return false
		}
	}
	if errors.Is(err, mux.ErrSessionClosed) ||
		errors.Is(err, mux.ErrDeadlineExceeded) ||
		errors.Is(err, mux.ErrStreamClosed) ||
		errors.Is(err, io.ErrClosedPipe) ||
		errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	_, ok := errors.AsType[*carrier.TransportError](err)
	return ok
}

func (c *Client) openDownloadStream(ctx context.Context, remotePath string, startOffset int64, allowedRoots []string) (*mux.Stream, error) {
	if startOffset < 0 {
		startOffset = 0
	}
	args := map[string]any{
		"path":   remotePath,
		"offset": startOffset,
	}
	if len(allowedRoots) > 0 {
		roots := make([]any, len(allowedRoots))
		for i, r := range allowedRoots {
			roots[i] = r
		}
		args["allowed_roots"] = roots
	}
	return c.pc.OpenStream(ctx, "fs.download", args)
}

func computeStreamResumeOffset(opts TransferOptions, partPath string, info *remoteFileStat) int64 {
	if opts.ResumeOffset <= 0 || strings.TrimSpace(opts.PartFilePath) == "" {
		return 0
	}
	if opts.ExpectedFileSize > 0 && (info.fileSize != opts.ExpectedFileSize || info.mtime != opts.ExpectedMtime) {
		return 0
	}
	fi, statErr := os.Lstat(partPath)
	if statErr != nil || fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() || fi.Size() <= 0 {
		return 0
	}
	actual := min(fi.Size(), opts.ResumeOffset)
	if actual > info.fileSize {
		return 0
	}
	return actual
}

func readStreamChunk(stream *mux.Stream, buf []byte, timeout time.Duration) (int, error) {
	if timeout > 0 {
		_ = stream.SetReadDeadline(time.Now().Add(timeout))
	}
	return stream.Read(buf)
}

type streamDownloadOpenResult struct {
	st          *mux.Stream
	stInfo      *remoteFileStat
	startOffset int64
	handled     bool
	fallback    *downloadStreamFallback
	err         error
}

func (c *Client) openDownloadStreamAndStat(
	ctx context.Context,
	remotePath, partPath string,
	opts TransferOptions,
	allowedRoots []string,
) streamDownloadOpenResult {
	if c.pc.ActiveTransport() != handshake.TransportUnaryHTTP {
		// Stat before opening fs.download on an already-upgraded stream so small metadata RPCs
		// are not head-of-line blocked behind initial download frames on a slow downlink.
		stInfo, err := c.statRemoteFileForStream(ctx, remotePath, allowedRoots)
		if err != nil {
			if ctx.Err() != nil {
				return streamDownloadOpenResult{handled: true, err: ctx.Err()}
			}
			return streamDownloadOpenResult{fallback: &downloadStreamFallback{forceUnary: true}}
		}
		if stInfo.fileType == "dir" {
			return streamDownloadOpenResult{handled: true, err: &Error{Code: "not_a_file", Message: "path is a directory"}}
		}
		if err := checkResolvedAllowedRoots(stInfo.resolvedPath, allowedRoots); err != nil {
			return streamDownloadOpenResult{handled: true, err: err}
		}
		startOffset := computeStreamResumeOffset(opts, partPath, stInfo)
		if startOffset == stInfo.fileSize && stInfo.fileSize > 0 {
			return streamDownloadOpenResult{
				fallback: &downloadStreamFallback{
					offset:          startOffset,
					expectedSize:    stInfo.fileSize,
					expectedMtime:   stInfo.mtime,
					resolvedPath:    stInfo.resolvedPath,
					completedChunks: opts.ResumeCompletedChunks,
					resumedFrom:     startOffset,
					forceUnary:      false,
				},
			}
		}
		st, err := c.openDownloadStream(ctx, remotePath, startOffset, allowedRoots)
		if err != nil {
			if ctx.Err() != nil {
				return streamDownloadOpenResult{handled: true, err: ctx.Err()}
			}
			return streamDownloadOpenResult{fallback: &downloadStreamFallback{forceUnary: true}}
		}
		return streamDownloadOpenResult{st: st, stInfo: stInfo, startOffset: startOffset}
	}

	if opts.ResumeOffset > 0 {
		return streamDownloadOpenResult{}
	}
	st, err := c.openDownloadStream(ctx, remotePath, 0, allowedRoots)
	if err != nil {
		if ctx.Err() != nil {
			return streamDownloadOpenResult{handled: true, err: ctx.Err()}
		}
		return streamDownloadOpenResult{}
	}
	stInfo, err := c.statRemoteFileForStream(ctx, remotePath, allowedRoots)
	if err != nil {
		_ = st.Reset("stat_failed", "stat failed")
		if ctx.Err() != nil {
			return streamDownloadOpenResult{handled: true, err: ctx.Err()}
		}
		return streamDownloadOpenResult{fallback: &downloadStreamFallback{forceUnary: true}}
	}
	if stInfo.fileType == "dir" {
		_ = st.Reset("not_a_file", "path is a directory")
		return streamDownloadOpenResult{handled: true, err: &Error{Code: "not_a_file", Message: "path is a directory"}}
	}
	if err := checkResolvedAllowedRoots(stInfo.resolvedPath, allowedRoots); err != nil {
		_ = st.Reset("permission_denied", err.Error())
		return streamDownloadOpenResult{handled: true, err: err}
	}
	return streamDownloadOpenResult{st: st, stInfo: stInfo}
}

type streamFirstChunkResult struct {
	st         *mux.Stream
	stopCancel func() bool
	n          int
	readErr    error
	handled    bool
	fallback   *downloadStreamFallback
	err        error
}

func (c *Client) readFirstDownloadStreamChunk(
	ctx context.Context,
	st *mux.Stream,
	stopCancel func() bool,
	remotePath string,
	startOffset int64,
	stInfo *remoteFileStat,
	allowedRoots []string,
	buf []byte,
) streamFirstChunkResult {
	activeMode := c.pc.ActiveTransport()
	firstTimeout := c.chunkTimeout
	remaining := stInfo.fileSize - startOffset
	if activeMode == handshake.TransportHTTPDuplex && remaining > httpDuplexSlowFallbackMinFileSize {
		if firstTimeout <= 0 || firstTimeout > httpDuplexFirstChunkProbeTimeout {
			firstTimeout = httpDuplexFirstChunkProbeTimeout
		}
	}

	firstStart := time.Now()
	n, rErr := readStreamChunk(st, buf, firstTimeout)
	if n == 0 && rErr != nil && !errors.Is(rErr, io.EOF) {
		stopCancel()
		if errors.Is(rErr, mux.ErrDeadlineExceeded) {
			_ = st.Reset("slow_stream", "stream first chunk timed out; falling back to unary")
		} else {
			_ = st.Close()
		}
		if ctx.Err() != nil {
			return streamFirstChunkResult{st: st, stopCancel: stopCancel, readErr: rErr, handled: true, err: ctx.Err()}
		}
		if resetErr, ok := errors.AsType[*mux.StreamResetError](rErr); ok && (resetErr.Code == "stream_unsupported" || resetErr.Code == "plugin_not_staged" || resetErr.Code == "tunnel_unsupported") && c.hasPluginArtifact() {
			if payload, sha256Sum, entry, rerr := c.resolveArtifact(ctx); rerr == nil && len(payload) > 0 {
				if _, loadErr := c.pc.PluginLoad(ctx, session.PluginLoadRequest{
					PluginID:  PluginID,
					PluginVer: PluginVer,
					Payload:   payload,
					SHA256:    sha256Sum,
					Entry:     entry,
				}); loadErr == nil {
					var err error
					st, err = c.openDownloadStream(ctx, remotePath, startOffset, allowedRoots)
					if err != nil {
						if ctx.Err() != nil {
							return streamFirstChunkResult{stopCancel: stopCancel, readErr: rErr, handled: true, err: ctx.Err()}
						}
						return streamFirstChunkResult{stopCancel: stopCancel, readErr: rErr, fallback: &downloadStreamFallback{forceUnary: true}}
					}
					stopCancel = context.AfterFunc(ctx, func() {
						_ = st.Reset("canceled", "context canceled")
					})
					firstStart = time.Now()
					n, rErr = readStreamChunk(st, buf, firstTimeout)
				}
			}
		}
		if n == 0 && rErr != nil && !errors.Is(rErr, io.EOF) {
			stopCancel()
			if errors.Is(rErr, mux.ErrDeadlineExceeded) {
				_ = st.Reset("slow_stream", "stream first chunk timed out; falling back to unary")
			} else {
				_ = st.Close()
			}
			if ctx.Err() != nil {
				return streamFirstChunkResult{st: st, stopCancel: stopCancel, readErr: rErr, handled: true, err: ctx.Err()}
			}
			return streamFirstChunkResult{st: st, stopCancel: stopCancel, readErr: rErr, fallback: &downloadStreamFallback{forceUnary: true}}
		}
	}
	if activeMode == handshake.TransportHTTPDuplex &&
		remaining > httpDuplexSlowFallbackMinFileSize &&
		int64(n) < remaining &&
		!errors.Is(rErr, io.EOF) &&
		time.Since(firstStart) >= httpDuplexFirstChunkSlowThreshold {
		stopCancel()
		_ = st.Reset("slow_stream", "http_duplex downlink throttled; falling back to unary")
		return streamFirstChunkResult{st: st, stopCancel: stopCancel, readErr: rErr, fallback: &downloadStreamFallback{forceUnary: true}}
	}
	if int64(n) < remaining && !errors.Is(rErr, io.EOF) && remaining > mux.DefaultInitialWindow {
		st.ExpandReceiveWindow(mux.DefaultReceiveWindow)
	}
	return streamFirstChunkResult{st: st, stopCancel: stopCancel, n: n, readErr: rErr}
}

func (c *Client) downloadToFileStream(
	ctx context.Context,
	remotePath, localDest, partPath string,
	opts TransferOptions,
	allowedRoots []string,
	onProgress func(TransferProgress),
) (*DownloadResponse, bool, *downloadStreamFallback, error) {
	opened := c.openDownloadStreamAndStat(ctx, remotePath, partPath, opts, allowedRoots)
	if opened.handled || opened.fallback != nil || opened.st == nil {
		return nil, opened.handled, opened.fallback, opened.err
	}
	st, stInfo, startOffset := opened.st, opened.stInfo, opened.startOffset
	stopCancel := context.AfterFunc(ctx, func() {
		_ = st.Reset("canceled", "context canceled")
	})

	buf := make([]byte, mux.MaxStreamDataChunk)
	first := c.readFirstDownloadStreamChunk(ctx, st, stopCancel, remotePath, startOffset, stInfo, allowedRoots, buf)
	if first.handled || first.fallback != nil || first.err != nil {
		return nil, first.handled, first.fallback, first.err
	}
	st, stopCancel, n, rErr := first.st, first.stopCancel, first.n, first.readErr
	defer func() {
		stopCancel()
		_ = st.Close()
	}()

	hasher := newTransferHasher(opts.ChecksumAlgorithm)
	pf, actualStart, err := openDownloadPartFile(partPath, startOffset, stInfo.fileSize, hasher)
	if err != nil {
		return nil, true, nil, err
	}
	if actualStart != startOffset {
		_ = pf.Close()
		_ = os.Remove(partPath)
		_ = st.Reset("resume_realign", "local part file changed; falling back to unary")
		return nil, false, &downloadStreamFallback{forceUnary: true}, nil
	}

	expectedSize := stInfo.fileSize
	expectedMtime := stInfo.mtime
	totalChunks := calcTotalChunks(expectedSize, opts.ChunkSize)
	offset := actualStart
	resumedFrom := actualStart
	retryCount := 0
	preservePartAllowed := opts.PreservePartOnError && strings.TrimSpace(opts.PartFilePath) != ""

	shouldPreservePart := func(runErr error) bool {
		if !preservePartAllowed || offset <= 0 {
			return false
		}
		if ctx.Err() == nil && IsResumableTransferError(runErr) {
			return true
		}
		return opts.PreservePartOnCancel && errors.Is(ctx.Err(), context.Canceled)
	}
	finishOnErr := func(runErr error) {
		if shouldPreservePart(runErr) {
			_ = pf.Sync()
			_ = pf.Close()
			return
		}
		_ = pf.Close()
		_ = os.Remove(partPath)
	}
	finishClosedOnErr := func(runErr error) {
		if shouldPreservePart(runErr) {
			return
		}
		_ = os.Remove(partPath)
	}
	completedChunksFor := func(done bool) int {
		if done {
			return totalChunks
		}
		completed := calcTotalChunks(offset, opts.ChunkSize)
		if offset == 0 {
			completed = 0
		}
		return min(completed, totalChunks)
	}
	reportProgress := func(done bool) {
		if onProgress == nil {
			return
		}
		onProgress(TransferProgress{
			TransferredBytes: offset,
			TotalBytes:       expectedSize,
			CompletedChunks:  completedChunksFor(done),
			TotalChunks:      totalChunks,
			RetryCount:       retryCount,
			ResumedFromBytes: resumedFrom,
		})
	}
	reportCheckpoint := func(done bool) {
		if opts.OnCheckpoint == nil {
			return
		}
		opts.OnCheckpoint(TransferCheckpoint{
			Offset:          offset,
			TotalBytes:      expectedSize,
			FileMtime:       expectedMtime,
			ResolvedPath:    stInfo.resolvedPath,
			PartFilePath:    partPath,
			CompletedChunks: completedChunksFor(done),
			TotalChunks:     totalChunks,
		})
	}

	if offset > 0 {
		reportCheckpoint(false)
		reportProgress(false)
	}
	startedAt := time.Now()

	for {
		if n > 0 {
			if _, err := pf.Write(buf[:n]); err != nil {
				finishOnErr(err)
				return nil, true, nil, err
			}
			if hasher != nil {
				hasher.Write(buf[:n])
			}
			offset += int64(n)
			reportCheckpoint(false)
			reportProgress(false)
			if rateErr := throttleTransferRate(ctx, startedAt, offset-resumedFrom, opts.MaxRateKiBps); rateErr != nil {
				finishOnErr(rateErr)
				return nil, true, nil, rateErr
			}
		}
		if errors.Is(rErr, io.EOF) {
			break
		}
		if rErr != nil {
			if ctx.Err() != nil {
				finishOnErr(ctx.Err())
				return nil, true, nil, ctx.Err()
			}
			if isStreamTransportFallbackError(rErr) {
				_ = st.Reset("fallback", "stream interrupted; falling back to unary")
				if offset > 0 {
					// Preserve already-persisted stream bytes so unary fallback resumes from this offset.
					_ = pf.Sync()
					_ = pf.Close()
					return nil, false, &downloadStreamFallback{
						offset:          offset,
						expectedSize:    expectedSize,
						expectedMtime:   expectedMtime,
						resolvedPath:    stInfo.resolvedPath,
						completedChunks: completedChunksFor(false),
						resumedFrom:     resumedFrom,
						forceUnary:      true,
					}, nil
				}
				_ = pf.Close()
				_ = os.Remove(partPath)
				return nil, false, &downloadStreamFallback{forceUnary: true}, nil
			}
			finishOnErr(rErr)
			return nil, true, nil, rErr
		}
		if err := ctx.Err(); err != nil {
			finishOnErr(err)
			return nil, true, nil, err
		}
		n, rErr = readStreamChunk(st, buf, c.chunkTimeout)
	}

	if err := pf.Sync(); err != nil {
		finishOnErr(err)
		return nil, true, nil, err
	}
	if err := pf.Close(); err != nil {
		finishClosedOnErr(err)
		return nil, true, nil, err
	}
	if offset != expectedSize {
		_ = os.Remove(partPath)
		return nil, true, nil, &Error{Code: "io_error", Message: fmt.Sprintf("remote file changed during chunked download (downloaded %d bytes, expected %d)", offset, expectedSize)}
	}

	var remoteSha, remoteMd5 string
	if opts.ChecksumAlgorithm != ChecksumNone {
		var hashErr error
		remoteSha, remoteMd5, hashErr = c.fetchRemoteDownloadDigestWithRetry(
			ctx, remotePath, expectedSize, expectedMtime, opts, allowedRoots, false,
			func() {
				retryCount++
				reportProgress(false)
			},
		)
		if hashErr != nil {
			finishClosedOnErr(hashErr)
			return nil, true, nil, hashErr
		}
	} else {
		postStat, postErr := c.statRemoteFileForStream(ctx, remotePath, allowedRoots)
		if postErr != nil {
			finishClosedOnErr(postErr)
			return nil, true, nil, postErr
		}
		if postStat.fileSize != expectedSize || postStat.mtime != expectedMtime {
			_ = os.Remove(partPath)
			return nil, true, nil, &Error{Code: "io_error", Message: "remote file changed during chunked download"}
		}
	}

	out := &DownloadResponse{
		ResolvedPath:      stInfo.resolvedPath,
		LocalPath:         localDest,
		FileSize:          expectedSize,
		Mtime:             expectedMtime,
		ChecksumAlgorithm: opts.ChecksumAlgorithm,
		Chunks:            totalChunks,
		ResumedFromBytes:  resumedFrom,
		ChunkRetries:      retryCount,
	}
	if err := applyVerifiedDownloadChecksum(out, opts.ChecksumAlgorithm, hasher, remoteSha, remoteMd5, partPath); err != nil {
		return nil, true, nil, err
	}
	reportProgress(true)
	if err := os.Rename(partPath, localDest); err != nil {
		_ = os.Remove(partPath)
		return nil, true, nil, err
	}
	if opts.PreserveMtime {
		applyMtimeToLocalFile(localDest, out.Mtime)
	}
	return out, true, nil, nil
}
