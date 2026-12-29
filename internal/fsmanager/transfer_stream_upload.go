package fsmanager

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/session"
)

func (c *Client) ensurePluginLoadedForStream(ctx context.Context) {
	if !c.hasPluginArtifact() {
		return
	}
	caps, err := c.pc.Capabilities(ctx)
	if err != nil || caps == nil {
		return
	}
	if slices.Contains(caps.CachedPlugins, PluginID+"@"+PluginVer) {
		return
	}
	payload, sha256Sum, entry, err := c.resolveArtifact(ctx)
	if err != nil || len(payload) == 0 {
		return
	}
	_, _ = c.pc.PluginLoad(ctx, session.PluginLoadRequest{
		PluginID:  PluginID,
		PluginVer: PluginVer,
		Payload:   payload,
		SHA256:    sha256Sum,
		Entry:     entry,
	})
}

func (c *Client) uploadReaderStream(ctx context.Context, remotePath string, r io.Reader, totalSize int64, opts TransferOptions, allowedRoots []string, onProgress func(TransferProgress)) (*UploadResponse, bool, error) {
	ctx = carrier.WithRequestClass(ctx, carrier.RequestClassUpload)
	if c.pc.ActiveTransport() == handshake.TransportUnaryHTTP {
		return nil, false, nil
	}
	var (
		seeker   io.ReadSeeker
		startPos int64
	)
	if rs, ok := r.(io.ReadSeeker); ok {
		if pos, err := rs.Seek(0, io.SeekCurrent); err == nil {
			seeker = rs
			startPos = pos
		}
	}
	tryFallback := func(err error, readBytes int64) bool {
		if !isUnsupportedUploadStreamErr(err) {
			return false
		}
		if readBytes == 0 {
			return true
		}
		if seeker != nil {
			if _, seekErr := seeker.Seek(startPos, io.SeekStart); seekErr == nil {
				return true
			}
		}
		return false
	}

	st, handled, err := c.openUploadStream(ctx, remotePath, opts, allowedRoots)
	if handled || st == nil {
		return nil, handled, err
	}
	stopCancel := context.AfterFunc(ctx, func() {
		_ = st.Reset("canceled", "context canceled")
	})
	defer func() {
		stopCancel()
		_ = st.Close()
	}()

	hasher := newTransferHasher(opts.ChecksumAlgorithm)
	offset, chunks, handled, err := c.writeUploadStream(ctx, st, r, totalSize, opts, hasher, onProgress, tryFallback)
	if handled {
		return nil, true, err
	}
	if err != nil {
		return nil, false, nil
	}
	if handled, err := c.finalizeUploadStreamWrite(ctx, st, offset, tryFallback); handled {
		return nil, true, err
	} else if err != nil {
		return nil, false, nil
	}

	if chunks == 0 {
		chunks = 1
	}
	out, err := c.verifyStreamUpload(ctx, remotePath, offset, chunks, opts, allowedRoots, hasher)
	if err != nil {
		return nil, true, err
	}
	if onProgress != nil {
		onProgress(TransferProgress{
			TransferredBytes: offset,
			TotalBytes:       offset,
			CompletedChunks:  chunks,
			TotalChunks:      chunks,
		})
	}
	return out, true, nil
}

func (c *Client) openUploadStream(ctx context.Context, remotePath string, opts TransferOptions, allowedRoots []string) (*mux.Stream, bool, error) {
	c.ensurePluginLoadedForStream(ctx)
	args := map[string]any{
		"path":      remotePath,
		"overwrite": opts.overwriteEnabled(),
	}
	if len(allowedRoots) > 0 {
		roots := make([]any, len(allowedRoots))
		for i, root := range allowedRoots {
			roots[i] = root
		}
		args["allowed_roots"] = roots
	}
	st, err := c.pc.OpenStream(ctx, "fs.upload", args)
	if err != nil {
		if ctx.Err() != nil {
			return nil, true, ctx.Err()
		}
		if _, ok := errors.AsType[*mux.StreamResetError](err); ok && !isUnsupportedUploadStreamErr(err) {
			return nil, true, mapUploadStreamError(ctx, err)
		}
		return nil, false, nil
	}
	return st, false, nil
}

func (c *Client) writeUploadStream(
	ctx context.Context,
	st *mux.Stream,
	r io.Reader,
	totalSize int64,
	opts TransferOptions,
	hasher io.Writer,
	onProgress func(TransferProgress),
	tryFallback func(error, int64) bool,
) (int64, int, bool, error) {
	chunkSize := min(opts.ChunkSize, mux.MaxStreamDataChunk)
	buf := make([]byte, chunkSize)
	totalChunks := 0
	if totalSize >= 0 {
		totalChunks = calcTotalChunks(totalSize, chunkSize)
	}
	var offset int64
	chunks := 0
	startedAt := time.Now()

	for {
		if err := ctx.Err(); err != nil {
			_ = st.Reset("canceled", "context canceled")
			return offset, chunks, true, err
		}
		n, readErr := io.ReadFull(r, buf)
		if n > 0 {
			if c.chunkTimeout > 0 {
				_ = st.SetWriteDeadline(time.Now().Add(c.chunkTimeout))
			}
			if _, wErr := st.Write(buf[:n]); wErr != nil {
				if tryFallback(wErr, offset+int64(n)) {
					return offset, chunks, false, wErr
				}
				return offset, chunks, true, mapUploadStreamError(ctx, wErr)
			}
			if hasher != nil {
				_, _ = hasher.Write(buf[:n])
			}
			offset += int64(n)
			chunks++
			if onProgress != nil {
				onProgress(TransferProgress{
					TransferredBytes: offset,
					TotalBytes:       totalSize,
					CompletedChunks:  chunks,
					TotalChunks:      max(totalChunks, chunks),
				})
			}
			if rateErr := throttleTransferRate(ctx, startedAt, offset, opts.MaxRateKiBps); rateErr != nil {
				_ = st.Reset("canceled", rateErr.Error())
				return offset, chunks, true, rateErr
			}
		}
		if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
			return offset, chunks, false, nil
		}
		if readErr != nil {
			_ = st.Reset("read_failed", readErr.Error())
			return offset, chunks, true, readErr
		}
	}
}

func (c *Client) finalizeUploadStreamWrite(ctx context.Context, st *mux.Stream, offset int64, tryFallback func(error, int64) bool) (bool, error) {
	if err := st.CloseWrite(); err != nil {
		if tryFallback(err, offset) {
			return false, err
		}
		return true, mapUploadStreamError(ctx, err)
	}
	drainBuf := make([]byte, 256)
	for {
		if c.chunkTimeout > 0 {
			_ = st.SetReadDeadline(time.Now().Add(c.chunkTimeout))
		}
		_, rErr := st.Read(drainBuf)
		if errors.Is(rErr, io.EOF) {
			return false, nil
		}
		if rErr != nil {
			if tryFallback(rErr, offset) {
				return false, rErr
			}
			return true, mapUploadStreamError(ctx, rErr)
		}
	}
}

func (c *Client) verifyStreamUpload(ctx context.Context, remotePath string, offset int64, chunks int, opts TransferOptions, allowedRoots []string, hasher interface{ Sum([]byte) []byte }) (*UploadResponse, error) {
	out := &UploadResponse{
		ResolvedPath:       remotePath,
		ReceivedBytes:      offset,
		ChecksumAlgorithm:  opts.ChecksumAlgorithm,
		Chunks:             chunks,
		EffectiveChunkSize: min(opts.ChunkSize, mux.MaxStreamDataChunk),
	}
	if opts.PreserveMtime && opts.SourceMtime > 0 && opts.SourceMtime <= MaxUnixTimestampSeconds {
		mt := opts.SourceMtime
		_, _ = c.SetAttributesContext(ctx, SetAttributesRequest{
			Path:         remotePath,
			Mtime:        &mt,
			AllowedRoots: allowedRoots,
		})
	}
	if opts.ChecksumAlgorithm != ChecksumNone {
		localSum := hex.EncodeToString(hasher.Sum(nil))
		hashResp, hashErr := c.HashFileContext(ctx, remotePath, opts.ChecksumAlgorithm, allowedRoots)
		if hashErr != nil {
			return nil, hashErr
		}
		out.ResolvedPath = hashResp.ResolvedPath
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
		return out, nil
	}
	if stInfo, statErr := c.statRemoteFileForStream(ctx, remotePath, allowedRoots); statErr == nil && stInfo.resolvedPath != "" {
		if err := checkResolvedAllowedRoots(stInfo.resolvedPath, allowedRoots); err != nil {
			return nil, err
		}
		out.ResolvedPath = stInfo.resolvedPath
	}
	return out, nil
}

func isUnsupportedUploadStreamErr(err error) bool {
	resetErr, ok := errors.AsType[*mux.StreamResetError](err)
	if !ok {
		return false
	}
	switch resetErr.Code {
	case "stream_unsupported", "unknown_stream", "unsupported", "invalid_stream", "invalid_target", "tunnel_unsupported":
		return true
	default:
		return false
	}
}

func mapUploadStreamError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if resetErr, ok := errors.AsType[*mux.StreamResetError](err); ok {
		code := resetErr.Code
		msgLower := strings.ToLower(strings.TrimSpace(resetErr.Message))
		switch {
		case code == "file_exists" || strings.HasPrefix(msgLower, "already_exists") || strings.HasPrefix(msgLower, "file_exists") || strings.Contains(msgLower, "already exists"):
			code = "already_exists"
		case code == "tunnel_denied" || strings.HasPrefix(msgLower, "permission_denied"):
			code = "permission_denied"
		case strings.HasPrefix(msgLower, "path_not_found"):
			code = "path_not_found"
		case strings.HasPrefix(msgLower, "invalid_argument"):
			code = "invalid_argument"
		case strings.HasPrefix(msgLower, "write_failed"):
			code = "write_failed"
		case code == "tunnel_io_failed":
			code = "io_error"
		case code == "":
			code = "io_error"
		}
		return &Error{Code: code, Message: resetErr.Message}
	}
	return err
}
