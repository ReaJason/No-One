package fsmanager

import (
	"context"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/mux"
	"noone/internal/comm/session"
)

const (
	MinChunkMaxRetries       = 0
	DefaultChunkMaxRetries   = 3
	MaxChunkMaxRetries       = 10
	DefaultChunkRetryBackoff = 250 * time.Millisecond
	maxChunkRetryBackoff     = 2 * time.Second
)

type TransferCheckpoint struct {
	Offset          int64
	TotalBytes      int64
	FileMtime       int64
	ResolvedPath    string
	UploadID        string
	PartFilePath    string
	CompletedChunks int
	TotalChunks     int
}

type UploadProbeResult struct {
	Supported          bool
	LegacyStrictOffset bool
	Exists             bool
	ReceivedBytes      int64
	NodeID             string
}

func (c *Client) QueryUploadOffsetContext(ctx context.Context, uploadID string, allowedRoots []string) (*UploadProbeResult, error) {
	return c.QueryUploadOffsetWithOptionsContext(ctx, uploadID, "", TransferOptions{}, allowedRoots)
}

func (c *Client) QueryUploadOffsetWithOptionsContext(ctx context.Context, uploadID, remotePath string, opts TransferOptions, allowedRoots []string) (*UploadProbeResult, error) {
	if strings.TrimSpace(uploadID) == "" {
		return &UploadProbeResult{Supported: false}, nil
	}
	probeCtx := carrier.WithRequestClass(ctx, carrier.RequestClassUpload)
	if opts.EffectivePinUploadEndpoint() {
		probeCtx = carrier.WithRouteAffinityKey(probeCtx, uploadID)
	}
	args := map[string]any{
		"action":    []byte("upload"),
		"upload_id": []byte(uploadID),
		"probe":     []byte("1"),
	}
	applyRemoteStagingArgs(args, remotePath, opts)
	res, err := c.execContext(probeCtx, args, allowedRoots)
	if err != nil {
		if fsErr, ok := errors.AsType[*Error](err); ok {
			switch fsErr.Code {
			case "invalid_argument", "invalid_range", "invalid_action":
				return &UploadProbeResult{Supported: false, LegacyStrictOffset: true}, nil
			}
		}
		return nil, err
	}
	rawBytes := strings.TrimSpace(stringValue(res, "received_bytes"))
	if rawBytes == "" {
		return &UploadProbeResult{Supported: false, LegacyStrictOffset: false}, nil
	}
	received, ok := parseDeclarativeInt64(rawBytes)
	if !ok || received < 0 {
		return &UploadProbeResult{Supported: false, LegacyStrictOffset: false}, nil
	}
	return &UploadProbeResult{
		Supported:     true,
		Exists:        boolValue(res, "exists"),
		ReceivedBytes: received,
		NodeID:        strings.TrimSpace(stringValue(res, "node_id")),
	}, nil
}

func isRetryableChunkError(outerCtx context.Context, err error) bool {
	if err == nil || outerCtx.Err() != nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if trErr, ok := errors.AsType[*carrier.TransportError](err); ok {
		switch trErr.Code {
		case carrier.ErrCodeTimeout,
			carrier.ErrCodeNetworkError,
			carrier.TransportErrConnectionRefused,
			carrier.TransportErrDNSFailed,
			carrier.TransportErrProxyFailed:
			return true
		case carrier.ErrCodeProtocolError:
			return trErr.HTTPStatus == 0 || trErr.HTTPStatus == 408 || trErr.HTTPStatus == 429 || trErr.HTTPStatus >= 500
		case carrier.ErrCodeHTTPStatus, carrier.TransportErrUnauthenticated:
			return trErr.HTTPStatus == 408 || trErr.HTTPStatus == 429 || trErr.HTTPStatus >= 500
		default:
			return false
		}
	}
	if sessErr, ok := errors.AsType[*session.SessionError](err); ok {
		switch sessErr.Code {
		case session.ErrCodeExecTimeout, "timeout":
			return true
		default:
			return false
		}
	}
	if fsErr, ok := errors.AsType[*Error](err); ok {
		switch fsErr.Code {
		case "timeout", session.ErrCodeExecTimeout, "chunk_corrupted":
			return true
		default:
			return false
		}
	}
	if errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, mux.ErrDeadlineExceeded) ||
		errors.Is(err, mux.ErrStreamClosed) ||
		errors.Is(err, mux.ErrSessionClosed) {
		return true
	}
	_, ok := errors.AsType[net.Error](err)
	return ok
}

func IsResumableTransferError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if fsErr, ok := errors.AsType[*Error](err); ok {
		switch fsErr.Code {
		case "permission_denied", "path_not_found", "not_a_file", "already_exists",
			"invalid_argument", "invalid_range", "payload_too_large",
			"checksum_mismatch", "unsupported_runtime", "invalid_action":
			return false
		case "io_error":
			if strings.Contains(fsErr.Message, "remote file changed") {
				return false
			}
			return true
		default:
			return true
		}
	}
	if trErr, ok := errors.AsType[*carrier.TransportError](err); ok {
		switch trErr.Code {
		case carrier.ErrCodeInvalidEndpoint, carrier.ErrCodeInvalidProxy,
			carrier.ErrCodeInvalidTLSCA, carrier.TransportErrInvalidCACert,
			carrier.ErrCodeInvalidHeaders, carrier.ErrCodeInvalidQuery,
			carrier.ErrCodePayloadTooLarge,
			carrier.ErrCodeTLSError, carrier.TransportErrTLSVerifyFailed,
			carrier.ErrCodeRedirectBlocked, carrier.TransportErrScriptNotDeployed:
			return false
		default:
			return true
		}
	}
	if sessErr, ok := errors.AsType[*session.SessionError](err); ok {
		return sessErr.Code != session.ErrCodeSiteRevoked
	}
	return true
}

func chunkRetryBaseBackoff(opts TransferOptions) time.Duration {
	if opts.ChunkRetryBackoff > 0 {
		return opts.ChunkRetryBackoff
	}
	return DefaultChunkRetryBackoff
}

func waitChunkRetryBackoffWithOptions(ctx context.Context, opts TransferOptions, attempt int) error {
	base := chunkRetryBaseBackoff(opts)
	maxBackoff := max(opts.EffectiveRetryBackoffMax(), base)
	delay := base
	for range attempt {
		if delay >= maxBackoff {
			delay = maxBackoff
			break
		}
		delay *= 2
	}
	delay = min(delay, maxBackoff)
	if delay <= 0 {
		return ctx.Err()
	}
	if opts.EffectiveRetryJitter() && delay >= 4*time.Millisecond {
		minMs := int((delay * 3 / 4) / time.Millisecond)
		maxMs := int(delay / time.Millisecond)
		if maxMs > minMs {
			delay = time.Duration(secureRandIntRange(minMs, maxMs)) * time.Millisecond
		}
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func parseExpectedUploadOffset(err error) (int64, bool) {
	fsErr, ok := errors.AsType[*Error](err)
	if !ok || fsErr.Code != "invalid_range" {
		return 0, false
	}
	const prefix = "expected offset "
	idx := strings.Index(fsErr.Message, prefix)
	if idx < 0 {
		return 0, false
	}
	rest := fsErr.Message[idx+len(prefix):]
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	off, parseErr := strconv.ParseInt(rest[:end], 10, 64)
	if parseErr != nil || off < 0 {
		return 0, false
	}
	return off, true
}

func seekUploadReaderToOffset(r io.Reader, targetOffset int64, hasher hash.Hash) (int64, error) {
	if hasher != nil {
		hasher.Reset()
	}
	rs, canSeek := r.(io.ReadSeeker)
	if targetOffset <= 0 {
		if canSeek {
			if _, err := rs.Seek(0, io.SeekStart); err != nil {
				return 0, err
			}
		}
		return 0, nil
	}
	if !canSeek {
		return 0, nil
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	if hasher != nil {
		if _, err := io.CopyN(hasher, rs, targetOffset); err != nil {
			return 0, err
		}
		return targetOffset, nil
	}
	pos, err := rs.Seek(targetOffset, io.SeekStart)
	if err != nil {
		return 0, err
	}
	return pos, nil
}

func openDownloadPartFile(partPath string, resumeOffset, expectedSize int64, hasher hash.Hash) (*os.File, int64, error) {
	if hasher != nil {
		hasher.Reset()
	}
	if st, err := os.Lstat(partPath); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return nil, 0, &Error{Code: "permission_denied", Message: "refusing symlink download part file"}
		}
		if st.IsDir() {
			return nil, 0, &Error{Code: "io_error", Message: "download part path is a directory"}
		}
		if resumeOffset > 0 && st.Size() > 0 {
			actual := min(st.Size(), resumeOffset)
			if expectedSize <= 0 || actual <= expectedSize {
				pf, openErr := os.OpenFile(partPath, os.O_RDWR, 0o600)
				if openErr == nil {
					if st.Size() > actual {
						if truncErr := pf.Truncate(actual); truncErr != nil {
							_ = pf.Close()
							return nil, 0, truncErr
						}
					}
					if hasher != nil {
						if _, copyErr := io.CopyN(hasher, pf, actual); copyErr != nil {
							_ = pf.Close()
							return nil, 0, copyErr
						}
					} else if _, seekErr := pf.Seek(actual, io.SeekStart); seekErr != nil {
						_ = pf.Close()
						return nil, 0, seekErr
					}
					return pf, actual, nil
				}
			}
		}
	} else if !os.IsNotExist(err) {
		return nil, 0, err
	}

	pf, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, 0, fmt.Errorf("open download part file: %w", err)
	}
	return pf, 0, nil
}

func resetDownloadPartFile(pf *os.File, hasher hash.Hash) error {
	if hasher != nil {
		hasher.Reset()
	}
	if err := pf.Truncate(0); err != nil {
		return err
	}
	_, err := pf.Seek(0, io.SeekStart)
	return err
}

func calcResumedTotalChunks(resumedChunks int, remainingBytes int64, chunkSize int) int {
	if remainingBytes <= 0 {
		if resumedChunks > 0 {
			return resumedChunks
		}
		return 1
	}
	return resumedChunks + calcTotalChunks(remainingBytes, chunkSize)
}
