package fsmanager

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
)

type ArtifactResolver func(ctx context.Context) (payload []byte, entry string, err error)

// Client invokes fs.manager v1.3.0 over an NNEP/3.0 endpoint session.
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

func (c *Client) execContextWithTimeout(ctx context.Context, args map[string]any, allowedRoots []string, pluginTimeoutMS uint32) (map[string]any, error) {
	return c.execContextWithOptions(ctx, args, allowedRoots, pluginTimeoutMS, false)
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

func isWindowsDrivePath(p string) bool {
	return len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z'))
}

// RemoteBaseName extracts the final path segment from either Unix or Windows remote paths.
func RemoteBaseName(remotePath string) string {
	clean := strings.ReplaceAll(strings.TrimSpace(remotePath), "\\", "/")
	clean = strings.TrimRight(clean, "/")
	if clean == "" || (len(clean) == 2 && isWindowsDrivePath(clean)) {
		return "download.bin"
	}
	base := path.Base(clean)
	if base == "" || base == "." || base == "/" || base == ".." {
		return "download.bin"
	}
	return base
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
	if len(allowedRoots) == 0 {
		return nil
	}
	if strings.TrimSpace(targetPath) == "" {
		return &Error{Code: "permission_denied", Message: "explicit path required when allowed_roots is configured"}
	}
	cleanTarget := cleanRemotePath(targetPath)
	if !strings.HasPrefix(cleanTarget, "/") && !isWindowsDrivePath(cleanTarget) {
		return &Error{Code: "permission_denied", Message: "relative path rejected when allowed_roots is configured"}
	}
	for _, r := range allowedRoots {
		cleanRoot := cleanRemotePath(r)
		cmpTarget := cleanTarget
		cmpRoot := cleanRoot
		if isWindowsDrivePath(cleanRoot) && isWindowsDrivePath(cleanTarget) {
			cmpTarget = strings.ToLower(cmpTarget)
			cmpRoot = strings.ToLower(cmpRoot)
		}
		if cmpTarget == cmpRoot {
			return nil
		}
		prefix := cmpRoot
		if !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
		if strings.HasPrefix(cmpTarget, prefix) {
			return nil
		}
	}
	return &Error{Code: "permission_denied", Message: "path outside allowed_roots"}
}

func cleanRemotePath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if p == "" {
		return ""
	}
	if isWindowsDrivePath(p) {
		drive := strings.ToUpper(p[:2])
		rest := p[2:]
		if rest == "" || rest == "/" {
			return drive + "/"
		}
		if !strings.HasPrefix(rest, "/") {
			return drive + path.Clean(rest)
		}
		return drive + path.Clean(rest)
	}
	return path.Clean(p)
}

// EnsureWithinLocalDir guarantees that destPath resolves strictly inside baseDir (for MCP file_download safety).
func EnsureWithinLocalDir(baseDir, destPath string) (string, error) {
	if strings.TrimSpace(destPath) == "" {
		return "", &Error{Code: "permission_denied", Message: "empty local destination path"}
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	if realBase, err := filepath.EvalSymlinks(absBase); err == nil {
		absBase = realBase
	}
	var candidate string
	switch {
	case filepath.IsAbs(destPath):
		candidate = filepath.Clean(destPath)
	case strings.HasPrefix(destPath, "/") || strings.HasPrefix(destPath, `\`) || isWindowsDrivePath(destPath):
		return "", &Error{Code: "permission_denied", Message: "local destination escapes workspace download directory"}
	default:
		candidate = filepath.Clean(filepath.Join(absBase, destPath))
	}
	// Resolve existing ancestor symlinks so a symlink inside baseDir cannot escape outside
	resolved := resolveLocalRealOrParent(candidate)
	rel, err := filepath.Rel(absBase, resolved)
	if err != nil || rel == ".." || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", &Error{Code: "permission_denied", Message: "local destination escapes workspace download directory"}
	}
	return resolved, nil
}

func resolveLocalRealOrParent(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if realPath, err := filepath.EvalSymlinks(abs); err == nil {
		return realPath
	}
	var tail []string
	cur := abs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if realAnc, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{realAnc}, tail...)
			return filepath.Join(parts...)
		}
	}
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
	clean := cleanRemotePath(resolvedPath)
	if clean == "" || clean == "/" || (len(clean) == 3 && isWindowsDrivePath(clean) && clean[2] == '/') {
		return ""
	}
	parent := path.Dir(clean)
	if parent == "." || parent == clean {
		return ""
	}
	if len(parent) == 2 && isWindowsDrivePath(parent) {
		return parent + "/"
	}
	return parent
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
	if fsErr, ok := errors.AsType[*Error](err); ok && fsErr.Code == "payload_too_large" {
		return true
	}
	if sessErr, ok := errors.AsType[*session.SessionError](err); ok && sessErr.Code == "payload_too_large" {
		return true
	}
	if trErr, ok := errors.AsType[*carrier.TransportError](err); ok {
		switch trErr.Code {
		case carrier.ErrCodeTimeout, carrier.ErrCodeHTTPStatus, carrier.ErrCodeProtocolError:
			return true
		}
	}
	return false
}
