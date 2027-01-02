package fsmanager

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"strings"
	"sync"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/pathguard"
)

type ArtifactResolver func(ctx context.Context) (payload []byte, entry string, err error)

// Client invokes fs.manager v1.4.0 over an NNEP/3.0 endpoint session.
type Client struct {
	pc           session.EndpointSession
	mu           sync.Mutex
	resolver     ArtifactResolver
	payload      []byte
	sha256       []byte
	entry        string
	chunkTimeout time.Duration
}

func NewClient(pc session.EndpointSession, payload []byte, entry string) *Client {
	return NewClientWithTimeout(pc, payload, entry, 0)
}

// NewClientWithTimeout binds a per-request/per-chunk timeout so multi-chunk transfers are not bounded by a single request timeout.
func NewClientWithTimeout(pc session.EndpointSession, payload []byte, entry string, chunkTimeout time.Duration) *Client {
	return &Client{
		pc:           pc,
		payload:      payload,
		sha256:       session.ComputePluginSHA256(payload),
		entry:        entry,
		chunkTimeout: chunkTimeout,
	}
}

func NewLazyClientWithTimeout(pc session.EndpointSession, resolver ArtifactResolver, chunkTimeout time.Duration) *Client {
	return &Client{
		pc:           pc,
		resolver:     resolver,
		chunkTimeout: chunkTimeout,
	}
}

// SetChunkTimeout updates the per-chunk and first-stream-chunk stall probe timeout on Client.
func (c *Client) SetChunkTimeout(chunkTimeout time.Duration) {
	c.chunkTimeout = chunkTimeout
}

func (c *Client) hasPluginArtifact() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.payload) > 0 || c.resolver != nil
}

func (c *Client) resolveArtifact(ctx context.Context) ([]byte, []byte, string, error) {
	c.mu.Lock()
	if len(c.payload) > 0 || c.resolver == nil {
		p, s, e := c.payload, c.sha256, c.entry
		c.mu.Unlock()
		return p, s, e, nil
	}
	resolver := c.resolver
	c.mu.Unlock()

	payload, entry, err := resolver(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	sum := session.ComputePluginSHA256(payload)

	c.mu.Lock()
	if len(c.payload) == 0 {
		c.payload = payload
		c.sha256 = sum
		c.entry = entry
	}
	p, s, e := c.payload, c.sha256, c.entry
	c.mu.Unlock()
	return p, s, e, nil
}

func (c *Client) execContext(ctx context.Context, args map[string]any, allowedRoots []string) (map[string]any, error) {
	return c.execContextWithOptions(ctx, args, allowedRoots, 25000, false)
}

func (c *Client) execContextWithOptions(ctx context.Context, args map[string]any, allowedRoots []string, pluginTimeoutMS uint32, forceUnary bool) (map[string]any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pluginTimeoutMS == 0 || pluginTimeoutMS > session.MaxTimeoutMS {
		pluginTimeoutMS = session.MaxTimeoutMS
	}
	callCtx := ctx
	var cancel context.CancelFunc
	if c.chunkTimeout > 0 {
		timeout := c.chunkTimeout
		minTimeout := time.Duration(pluginTimeoutMS)*time.Millisecond + 5*time.Second
		if pluginTimeoutMS > 25000 && timeout < minTimeout {
			timeout = minTimeout
		}
		callCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	if action, ok := args["action"].([]byte); ok && string(action) == "upload" {
		callCtx = carrier.WithRequestClass(callCtx, carrier.RequestClassUpload)
	}
	if len(allowedRoots) > 0 {
		roots := make([]any, len(allowedRoots))
		for i, root := range allowedRoots {
			roots[i] = root
		}
		args["allowed_roots"] = roots
	}
	payload, sha256Sum, entry, err := c.resolveArtifact(callCtx)
	if err != nil {
		return nil, err
	}
	resp, err := c.pc.InvokePlugin(callCtx, session.PluginExecRequest{
		PluginID:   PluginID,
		PluginVer:  PluginVer,
		Payload:    payload,
		SHA256:     sha256Sum,
		Entry:      entry,
		Args:       args,
		TimeoutMS:  pluginTimeoutMS,
		ForceUnary: forceUnary,
	})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		code := resp.ErrorCode
		if code == "" {
			code = "plugin_error"
		}
		return nil, &Error{Code: code, Message: resp.ErrorMessage}
	}
	if stringValue(resp.Data, "ok") != "1" {
		code := stringValue(resp.Data, "error_code")
		if code == "" {
			code = "io_error"
		}
		return nil, &Error{Code: code, Message: stringValue(resp.Data, "error_message")}
	}
	return resp.Data, nil
}

// RemoteBaseName extracts the final path segment from either Unix or Windows remote paths.
func RemoteBaseName(remotePath string) string {
	return pathguard.RemoteBaseName(remotePath)
}

func checkResolvedAllowedRoots(resolvedPath string, allowedRoots []string) error {
	if len(allowedRoots) == 0 {
		return nil
	}
	if strings.TrimSpace(resolvedPath) == "" {
		return &Error{Code: "permission_denied", Message: "remote plugin omitted resolved_path under allowed_roots"}
	}
	if err := CheckAllowedRoots(resolvedPath, allowedRoots); err != nil {
		return &Error{Code: "permission_denied", Message: "resolved path outside allowed_roots"}
	}
	return nil
}

// CheckAllowedRoots enforces lexical path containment on the control plane before hitting the remote site.
func CheckAllowedRoots(targetPath string, allowedRoots []string) error {
	if err := pathguard.CheckAllowedRoots(targetPath, allowedRoots); err != nil {
		return &Error{Code: "permission_denied", Message: err.Error()}
	}
	return nil
}

// EnsureWithinLocalDir guarantees that destPath resolves strictly inside baseDir (for MCP file_download safety).
func EnsureWithinLocalDir(baseDir, destPath string) (string, error) {
	resolved, err := pathguard.EnsureWithinLocalDir(baseDir, destPath)
	if err != nil {
		if errors.Is(err, pathguard.ErrViolation) {
			return "", &Error{Code: "permission_denied", Message: err.Error()}
		}
		return "", err
	}
	return resolved, nil
}

func newTransferHasher(algo ChecksumAlgorithm) hash.Hash {
	switch algo {
	case ChecksumSHA256:
		return sha256.New()
	case ChecksumMD5:
		return md5.New()
	default:
		return nil
	}
}

func remoteParentPath(resolvedPath string) string {
	return pathguard.RemoteParentPath(resolvedPath)
}

func boolFlag(b bool) []byte {
	if b {
		return []byte("1")
	}
	return []byte("0")
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (c *Client) effectiveUploadChunkSize(requested int) int {
	c.mu.Lock()
	payloadLen := len(c.payload)
	c.mu.Unlock()
	maxChunk := max(envelope.MaxFramePayloadBytes-maxUnaryUploadHeadroomBytes-payloadLen, MinChunkSize)
	if requested > maxChunk {
		return maxChunk
	}
	return requested
}

func effectiveDownloadChunkSize(requested int) int {
	maxChunk := envelope.MaxFramePayloadBytes - maxUnaryFrameOverheadBytes
	if requested > maxChunk {
		return maxChunk
	}
	return requested
}

func shouldDowngradeDownloadChunkSize(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if fsErr, ok := errors.AsType[*Error](err); ok && (fsErr.Code == "payload_too_large" || fsErr.Code == "timeout") {
		return true
	}
	if sessErr, ok := errors.AsType[*session.SessionError](err); ok && (sessErr.Code == "payload_too_large" || sessErr.Code == session.ErrCodeExecTimeout) {
		return true
	}
	if trErr, ok := errors.AsType[*carrier.TransportError](err); ok {
		switch trErr.Code {
		case carrier.ErrCodeTimeout,
			carrier.ErrCodeHTTPStatus,
			carrier.ErrCodeProtocolError,
			carrier.ErrCodePayloadTooLarge:
			return true
		}
	}
	return false
}
