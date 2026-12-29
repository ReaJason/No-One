package fsmanager

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"math/big"
	"os"
	"strings"
	"time"
)

const (
	MinChunkTimeoutMS        = 5000
	DefaultChunkTimeoutMS    = 25000
	MaxChunkTimeoutMS        = 180000
	MaxDelayMS               = 50000
	MaxRateKiBpsLimit        = 102400
	MinRetryBackoffBaseMS    = 50
	MaxRetryBackoffBaseMS    = 10000
	MinRetryBackoffMaxMS     = 250
	MaxRetryBackoffMaxMS     = 60000
	DefaultNodeAffinityRetry = 5
	MaxNodeAffinityRetry     = 30
	MinAdaptiveChunkBytes    = 16 * 1024
	MaxSeparateHashMiB       = 512
	MinSeparateHashMiB       = 1
)

func secureRandIntRange(lo, hi int) int {
	if hi <= lo {
		return lo
	}
	span := int64(hi - lo + 1)
	n, err := rand.Int(rand.Reader, big.NewInt(span))
	if err != nil {
		return lo
	}
	return lo + int(n.Int64())
}

func pickNextChunkSize(opts TransferOptions, adaptiveCap, frameCap int) int {
	capBytes := frameCap
	if adaptiveCap > 0 && adaptiveCap < capBytes {
		capBytes = adaptiveCap
	}
	if capBytes < MinChunkSize {
		capBytes = MinChunkSize
	}
	if !opts.RandomChunkSize {
		requested := opts.ChunkSize
		if requested < MinChunkSize {
			requested = DefaultChunkSize
		}
		if requested > capBytes {
			return capBytes
		}
		return requested
	}
	lo := opts.MinChunkSizeBytes
	hi := opts.MaxChunkSizeBytes
	if lo < MinChunkSize {
		lo = MinChunkSize
	}
	if hi < lo {
		hi = lo
	}
	if hi > capBytes {
		hi = capBytes
	}
	if lo > hi {
		lo = hi
	}
	return secureRandIntRange(lo, hi)
}

func waitChunkJitterDelay(ctx context.Context, opts TransferOptions) (int, error) {
	if !opts.DelayEnabled || opts.MaxDelayMS <= 0 {
		return 0, ctx.Err()
	}
	lo := max(opts.MinDelayMS, 0)
	hi := max(min(opts.MaxDelayMS, MaxDelayMS), lo)
	ms := secureRandIntRange(lo, hi)
	if ms <= 0 {
		return 0, ctx.Err()
	}
	timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-timer.C:
		return ms, nil
	}
}

func waitShortAffinityJitter(ctx context.Context) error {
	ms := secureRandIntRange(50, 150)
	timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func throttleTransferRate(ctx context.Context, started time.Time, transferredSinceStart int64, maxRateKiBps int) error {
	if maxRateKiBps <= 0 || transferredSinceStart <= 0 {
		return ctx.Err()
	}
	bytesPerSec := float64(maxRateKiBps) * 1024.0
	wantElapsed := time.Duration((float64(transferredSinceStart) / bytesPerSec) * float64(time.Second))
	sleepDur := wantElapsed - time.Since(started)
	if sleepDur <= 5*time.Millisecond {
		return ctx.Err()
	}
	timer := time.NewTimer(sleepDur)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func computeChunkMD5Hex(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

func applyRemoteStagingArgs(args map[string]any, remotePath string, opts TransferOptions) {
	mode := opts.EffectiveStagingMode()
	if mode != "" && mode != StagingSystemTmp {
		args["staging_mode"] = []byte(mode)
	}
	if mode == StagingCustomDir && strings.TrimSpace(opts.RemoteTempDir) != "" {
		args["staging_dir"] = []byte(strings.TrimSpace(opts.RemoteTempDir))
	}
	if remotePath != "" {
		if _, exists := args["path"]; !exists {
			args["path"] = []byte(remotePath)
		}
	}
}

func applyMtimeToLocalFile(localDest string, mtime int64) {
	if mtime <= 0 || mtime > MaxUnixTimestampSeconds {
		return
	}
	ts := time.Unix(mtime, 0)
	_ = os.Chtimes(localDest, ts, ts)
}

// ApplyUploadPayloadSplitCap enforces a site-level connection payload_split_bytes
// ceiling without overwriting smaller explicit chunk sizes or random chunk bounds.
func ApplyUploadPayloadSplitCap(opts *TransferOptions, splitBytes int) int {
	if opts == nil || splitBytes <= 0 {
		return 0
	}
	if opts.RandomChunkSize {
		if opts.MaxChunkSizeBytes == 0 || opts.MaxChunkSizeBytes > splitBytes {
			opts.MaxChunkSizeBytes = splitBytes
		}
		if opts.MinChunkSizeBytes > opts.MaxChunkSizeBytes {
			opts.MinChunkSizeBytes = opts.MaxChunkSizeBytes
		}
		if opts.ChunkSize == 0 || opts.ChunkSize > splitBytes {
			opts.ChunkSize = splitBytes
		}
	} else if opts.ChunkSize == 0 || opts.ChunkSize > splitBytes {
		opts.ChunkSize = splitBytes
	}
	opts.ForceUnary = true
	return splitBytes
}
