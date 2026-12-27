package fsmanager

import (
	"cmp"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/session"
)

const (
	PluginID                     = "fs.manager"
	PluginVer                    = "1.3.0"
	MinChunkSize                 = 1024
	DefaultChunkSize             = 256 * 1024
	MaxChunkSize                 = 1024 * 1024
	maxUnaryFrameOverheadBytes   = 64 * 1024
	maxUnaryUploadHeadroomBytes  = 16 * 1024
	MaxWriteBytes                = 512 * 1024
	MaxReadBytes                 = 512 * 1024
	DefaultBinaryHexPreviewBytes = 256
)

var largeTransferSeparateHashThreshold int64 = 16 * 1024 * 1024

type ChecksumAlgorithm string

const (
	ChecksumNone   ChecksumAlgorithm = "none"
	ChecksumMD5    ChecksumAlgorithm = "md5"
	ChecksumSHA256 ChecksumAlgorithm = "sha256"
)

type TransferOptions struct {
	ChunkSize             int
	ChecksumAlgorithm     ChecksumAlgorithm
	UploadID              string
	Overwrite             *bool
	DisableAutoAbort      bool
	ChunkMaxRetries       int
	ChunkRetryBackoff     time.Duration
	ResumeOffset          int64
	ResumeCompletedChunks int
	PartFilePath          string
	PreservePartOnError   bool
	ExpectedFileSize      int64
	ExpectedMtime         int64
	ForceUnary            bool
	OnCheckpoint          func(TransferCheckpoint)
}

func (o TransferOptions) overwriteEnabled() bool {
	return o.Overwrite == nil || *o.Overwrite
}

type TransferProgress struct {
	TransferredBytes int64
	TotalBytes       int64
	CompletedChunks  int
	TotalChunks      int
	RetryCount       int
	ResumedFromBytes int64
}

func ParseChecksumAlgorithm(raw string, verify *bool) (ChecksumAlgorithm, error) {
	if verify != nil && !*verify {
		return ChecksumNone, nil
	}
	clean := strings.ToLower(strings.TrimSpace(raw))
	switch clean {
	case "":
		return ChecksumSHA256, nil
	case string(ChecksumNone):
		if verify != nil && *verify {
			return "", &Error{Code: "invalid_argument", Message: "checksum_algorithm cannot be none when verify_checksum is true"}
		}
		return ChecksumNone, nil
	case string(ChecksumMD5):
		return ChecksumMD5, nil
	case string(ChecksumSHA256):
		return ChecksumSHA256, nil
	default:
		return "", &Error{Code: "invalid_argument", Message: fmt.Sprintf("unsupported checksum_algorithm %q (expected sha256, md5, or none)", raw)}
	}
}

func ValidateTransferOptions(opts TransferOptions) error {
	if opts.ChunkSize < MinChunkSize || opts.ChunkSize > MaxChunkSize {
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("chunk_size must be between %d and %d bytes", MinChunkSize, MaxChunkSize),
		}
	}
	if opts.ChunkMaxRetries < MinChunkMaxRetries || opts.ChunkMaxRetries > MaxChunkMaxRetries {
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("chunk_max_retries must be between %d and %d", MinChunkMaxRetries, MaxChunkMaxRetries),
		}
	}
	switch opts.ChecksumAlgorithm {
	case ChecksumNone, ChecksumMD5, ChecksumSHA256:
		return nil
	default:
		return &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("unsupported checksum_algorithm %q", opts.ChecksumAlgorithm),
		}
	}
}

func calcTotalChunks(totalBytes int64, chunkSize int) int {
	if chunkSize <= 0 {
		return 0
	}
	if totalBytes <= 0 {
		return 1
	}
	return int((totalBytes + int64(chunkSize) - 1) / int64(chunkSize))
}

// Error represents a standardized fs.manager plugin or boundary error.
type Error struct {
	Code    string `json:"error_code"`
	Message string `json:"error_message"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	return e.Code
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

type Entry struct {
	Name          string `json:"name"`
	Path          string `json:"path"`
	Type          string `json:"type"` // dir | file | symlink | other
	Size          int64  `json:"size"`
	Mtime         int64  `json:"mtime"`
	Readable      bool   `json:"readable"`
	Writable      bool   `json:"writable"`
	Executable    *bool  `json:"executable,omitempty"`
	Mode          *int   `json:"mode,omitempty"`
	Atime         *int64 `json:"atime,omitempty"`
	SymlinkTarget string `json:"symlink_target,omitempty"`
}

type ListRequest struct {
	Path         string   `json:"path"`
	Page         int      `json:"page"`
	PageSize     int      `json:"page_size"`
	Sort         string   `json:"sort"`  // name | mtime | size
	Order        string   `json:"order"` // asc | desc
	ForcePlugin  bool     `json:"include_attributes,omitempty"`
	AllowedRoots []string `json:"-"`
}

type ListResponse struct {
	ResolvedPath string  `json:"resolved_path"`
	ParentPath   string  `json:"parent_path"`
	Total        int     `json:"total"`
	Page         int     `json:"page"`
	PageSize     int     `json:"page_size"`
	HasMore      bool    `json:"has_more"`
	Entries      []Entry `json:"entries"`
}

type ReadRequest struct {
	Path              string   `json:"path"`
	Mode              string   `json:"mode"` // bytes | lines
	Offset            int64    `json:"offset"`
	StartLine         int      `json:"start_line"`
	Limit             int      `json:"limit"`
	MaxBinaryHexBytes int      `json:"-"`
	AllowedRoots      []string `json:"-"`
}

type ReadResponse struct {
	ResolvedPath string `json:"resolved_path"`
	FileSize     int64  `json:"file_size"`
	Offset       int64  `json:"offset"`
	NextOffset   int64  `json:"next_offset"`
	EOF          bool   `json:"eof"`
	IsBinary     bool   `json:"is_binary"`
	Encoding     string `json:"encoding"`
	Content      []byte `json:"-"`
	ContentText  string `json:"content_text,omitempty"`
	ContentHex   string `json:"content_hex,omitempty"`
	BytesRead    int    `json:"bytes_read"`
}

type WriteRequest struct {
	Path          string   `json:"path"`
	Content       []byte   `json:"-"`
	CreateParents bool     `json:"create_parents"`
	Overwrite     bool     `json:"overwrite"`
	AllowedRoots  []string `json:"-"`
}

type WriteResponse struct {
	ResolvedPath string `json:"resolved_path"`
	BytesWritten int64  `json:"bytes_written"`
	Mtime        int64  `json:"mtime"`
}

type UploadResponse struct {
	ResolvedPath      string            `json:"resolved_path"`
	ReceivedBytes     int64             `json:"received_bytes"`
	SHA256            string            `json:"sha256,omitempty"`
	MD5               string            `json:"md5,omitempty"`
	ChecksumAlgorithm ChecksumAlgorithm `json:"checksum_algorithm"`
	Checksum          string            `json:"checksum,omitempty"`
	ChecksumVerified  bool              `json:"checksum_verified"`
	Chunks            int               `json:"chunks"`
	ResumedFromBytes  int64             `json:"resumed_from_bytes,omitempty"`
	ChunkRetries      int               `json:"chunk_retries,omitempty"`
}

type DownloadResponse struct {
	ResolvedPath      string            `json:"resolved_path"`
	LocalPath         string            `json:"local_path"`
	FileSize          int64             `json:"file_size"`
	Mtime             int64             `json:"mtime"`
	SHA256            string            `json:"sha256,omitempty"`
	MD5               string            `json:"md5,omitempty"`
	ChecksumAlgorithm ChecksumAlgorithm `json:"checksum_algorithm"`
	Checksum          string            `json:"checksum,omitempty"`
	ChecksumVerified  bool              `json:"checksum_verified"`
	Chunks            int               `json:"chunks"`
	ResumedFromBytes  int64             `json:"resumed_from_bytes,omitempty"`
	ChunkRetries      int               `json:"chunk_retries,omitempty"`
}

type HashResponse struct {
	ResolvedPath      string            `json:"resolved_path"`
	FileSize          int64             `json:"file_size"`
	Mtime             int64             `json:"mtime"`
	ChecksumAlgorithm ChecksumAlgorithm `json:"checksum_algorithm"`
	Checksum          string            `json:"checksum"`
	SHA256            string            `json:"sha256,omitempty"`
	MD5               string            `json:"md5,omitempty"`
}

type DeleteRequest struct {
	Path         string   `json:"path"`
	Recursive    bool     `json:"recursive"`
	AllowedRoots []string `json:"-"`
}

type DeleteResponse struct {
	ResolvedPath string `json:"resolved_path"`
	DeletedCount int    `json:"deleted_count"`
}

type MkdirRequest struct {
	Path          string   `json:"path"`
	CreateParents bool     `json:"create_parents"`
	AllowedRoots  []string `json:"-"`
}

type MkdirResponse struct {
	ResolvedPath string `json:"resolved_path"`
}

type RenameRequest struct {
	Path         string   `json:"path"`
	NewPath      string   `json:"new_path"`
	Overwrite    bool     `json:"overwrite"`
	AllowedRoots []string `json:"-"`
}

type RenameResponse struct {
	ResolvedPath string `json:"resolved_path"`
}

type CopyRequest struct {
	Path          string   `json:"path"`
	NewPath       string   `json:"new_path"`
	Overwrite     bool     `json:"overwrite"`
	Recursive     *bool    `json:"recursive,omitempty"`
	CreateParents bool     `json:"create_parents,omitempty"`
	AllowedRoots  []string `json:"-"`
}

type CopyResponse struct {
	ResolvedPath string `json:"resolved_path"`
	CopiedFiles  int    `json:"copied_files"`
	CopiedDirs   int    `json:"copied_dirs"`
	BytesCopied  int64  `json:"bytes_copied"`
}

// SetAttributesRequest edits permission bits and/or timestamps of a remote path.
// Nil fields are left untouched.
type SetAttributesRequest struct {
	Path         string   `json:"path"`
	Mode         *int     `json:"mode,omitempty"`
	Mtime        *int64   `json:"mtime,omitempty"`
	Atime        *int64   `json:"atime,omitempty"`
	AllowedRoots []string `json:"-"`
}

// SetAttributesResponse reports the post-change metadata returned by the plugin.
type SetAttributesResponse struct {
	ResolvedPath string `json:"resolved_path"`
	Mode         int    `json:"mode"`
	Mtime        int64  `json:"mtime"`
	Atime        int64  `json:"atime"`
}

// ArtifactResolver resolves the target-optimal fs.manager plugin artifact lazily once local boundary checks pass.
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

func (c *Client) List(req ListRequest) (*ListResponse, error) {
	return c.ListContext(context.Background(), req)
}

func (c *Client) ListContext(ctx context.Context, req ListRequest) (*ListResponse, error) {
	if err := CheckAllowedRoots(req.Path, req.AllowedRoots); err != nil {
		return nil, err
	}
	page := req.Page
	if page <= 0 {
		page = 1
	}
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 100
	}
	sortBy := req.Sort
	if sortBy == "" {
		sortBy = "name"
	}
	order := req.Order
	if order == "" {
		order = "asc"
	}
	args := map[string]any{
		"action":    []byte("list"),
		"page":      []byte(strconv.Itoa(page)),
		"page_size": []byte(strconv.Itoa(pageSize)),
		"sort":      []byte(sortBy),
		"order":     []byte(order),
	}
	if req.Path != "" {
		args["path"] = []byte(req.Path)
	}
	if !req.ForcePlugin && sortBy == "name" && order == "asc" && page == 1 {
		if resp, handled, err := c.listViaDeclarativeAPI(ctx, req, page, pageSize); handled {
			return resp, err
		}
	}
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := stringValue(res, "resolved_path")
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	var entries []Entry
	if raw := entriesJSON(res, "entries"); len(raw) > 0 {
		if err := json.Unmarshal(raw, &entries); err != nil {
			return nil, fmt.Errorf("decode entries: %w", err)
		}
	}
	if entries == nil {
		entries = []Entry{}
	}
	total := int(intValue(res, "total"))
	rp := int(intValue(res, "page"))
	rps := int(intValue(res, "page_size"))
	return &ListResponse{
		ResolvedPath: resolvedPath,
		ParentPath:   stringValue(res, "parent_path"),
		Total:        total,
		Page:         rp,
		PageSize:     rps,
		HasMore:      boolValue(res, "has_more"),
		Entries:      entries,
	}, nil
}

func (c *Client) Read(req ReadRequest) (*ReadResponse, error) {
	return c.ReadContext(context.Background(), req)
}

func (c *Client) ReadContext(ctx context.Context, req ReadRequest) (*ReadResponse, error) {
	if err := CheckAllowedRoots(req.Path, req.AllowedRoots); err != nil {
		return nil, err
	}
	mode := req.Mode
	if mode == "" {
		mode = "bytes"
	}
	args := map[string]any{
		"action": []byte("read"),
		"path":   []byte(req.Path),
		"mode":   []byte(mode),
	}
	if mode == "lines" {
		if req.StartLine > 0 {
			args["start_line"] = []byte(strconv.Itoa(req.StartLine))
		}
	} else {
		args["offset"] = []byte(strconv.FormatInt(req.Offset, 10))
	}
	if req.Limit > 0 {
		args["limit"] = []byte(strconv.Itoa(req.Limit))
	}
	if mode == "bytes" && req.Offset >= 0 && req.Limit <= 262144 {
		if resp, handled, err := c.readViaDeclarativeAPI(ctx, req); handled {
			return resp, err
		}
	}
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := stringValue(res, "resolved_path")
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	fileSize, _ := strconv.ParseInt(stringValue(res, "file_size"), 10, 64)
	off, _ := strconv.ParseInt(stringValue(res, "offset"), 10, 64)
	nextOff, _ := strconv.ParseInt(stringValue(res, "next_offset"), 10, 64)
	isBin := boolValue(res, "is_binary")
	content := bytesValue(res, "content")
	out := &ReadResponse{
		ResolvedPath: resolvedPath,
		FileSize:     fileSize,
		Offset:       off,
		NextOffset:   nextOff,
		EOF:          boolValue(res, "eof"),
		IsBinary:     isBin,
		Encoding:     stringValue(res, "encoding"),
		Content:      content,
		BytesRead:    len(content),
	}
	if isBin {
		// Default stays at 256 bytes so MCP file_read keeps LLM payloads compact;
		// WebAPI explicitly raises MaxBinaryHexBytes for interactive hex/image previews.
		hexCap := req.MaxBinaryHexBytes
		if hexCap <= 0 {
			hexCap = DefaultBinaryHexPreviewBytes
		}
		preview := content
		if len(preview) > hexCap {
			preview = preview[:hexCap]
		}
		out.ContentHex = hex.EncodeToString(preview)
	} else {
		out.ContentText = string(content)
	}
	return out, nil
}

func (c *Client) Write(req WriteRequest) (*WriteResponse, error) {
	return c.WriteContext(context.Background(), req)
}

func (c *Client) WriteContext(ctx context.Context, req WriteRequest) (*WriteResponse, error) {
	if err := CheckAllowedRoots(req.Path, req.AllowedRoots); err != nil {
		return nil, err
	}
	if len(req.Content) > MaxWriteBytes {
		return nil, &Error{Code: "payload_too_large", Message: "content exceeds 512 KiB; use chunked upload"}
	}
	args := map[string]any{
		"action":         []byte("write"),
		"path":           []byte(req.Path),
		"content":        req.Content,
		"create_parents": boolFlag(req.CreateParents),
		"overwrite":      boolFlag(req.Overwrite),
	}
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := stringValue(res, "resolved_path")
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	bw, _ := strconv.ParseInt(stringValue(res, "bytes_written"), 10, 64)
	mt, _ := strconv.ParseInt(stringValue(res, "mtime"), 10, 64)
	return &WriteResponse{
		ResolvedPath: resolvedPath,
		BytesWritten: bw,
		Mtime:        mt,
	}, nil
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

func (c *Client) AbortUploadContext(ctx context.Context, uploadID string, allowedRoots []string) error {
	if strings.TrimSpace(uploadID) == "" {
		return nil
	}
	_, err := c.execContext(ctx, map[string]any{
		"action":    []byte("upload"),
		"upload_id": []byte(uploadID),
		"abort":     []byte("1"),
	}, allowedRoots)
	return err
}

func (c *Client) UploadReaderContext(ctx context.Context, remotePath string, r io.Reader, totalSize int64, createParents bool, chunkSize int, allowedRoots []string, onProgress func(sent, total int64)) (*UploadResponse, error) {
	if chunkSize <= 0 || chunkSize > MaxChunkSize {
		chunkSize = DefaultChunkSize
	}
	if chunkSize < MinChunkSize {
		chunkSize = MinChunkSize
	}
	var cb func(TransferProgress)
	if onProgress != nil {
		cb = func(p TransferProgress) {
			onProgress(p.TransferredBytes, p.TotalBytes)
		}
	}
	return c.UploadReaderWithOptionsContext(ctx, remotePath, r, totalSize, createParents, TransferOptions{
		ChunkSize:         chunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, allowedRoots, cb)
}

func (c *Client) abortUploadBestEffort(uploadID string, allowedRoots []string) {
	if strings.TrimSpace(uploadID) == "" {
		return
	}
	abortCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = c.AbortUploadContext(abortCtx, uploadID, allowedRoots)
}

func (c *Client) HashFileContext(ctx context.Context, remotePath string, algo ChecksumAlgorithm, allowedRoots []string) (*HashResponse, error) {
	return c.hashFileContextWithOptions(ctx, remotePath, algo, allowedRoots, false)
}

func (c *Client) hashFileContextWithOptions(ctx context.Context, remotePath string, algo ChecksumAlgorithm, allowedRoots []string, forceUnary bool) (*HashResponse, error) {
	if err := CheckAllowedRoots(remotePath, allowedRoots); err != nil {
		return nil, err
	}
	if algo != ChecksumSHA256 && algo != ChecksumMD5 {
		return nil, &Error{Code: "invalid_argument", Message: fmt.Sprintf("unsupported checksum_algorithm %q for hash", algo)}
	}
	if !forceUnary {
		if resp, handled, err := c.hashViaDeclarativeAPI(ctx, remotePath, algo, allowedRoots); handled {
			return resp, err
		}
	}
	res, err := c.execContextWithOptions(ctx, map[string]any{
		"action": []byte("hash"),
		"path":   []byte(remotePath),
		"algo":   []byte(algo),
	}, allowedRoots, session.MaxTimeoutMS, forceUnary)
	if err != nil {
		return nil, err
	}
	resolvedPath := stringValue(res, "resolved_path")
	if err := checkResolvedAllowedRoots(resolvedPath, allowedRoots); err != nil {
		return nil, err
	}
	fileSize, err := strconv.ParseInt(strings.TrimSpace(stringValue(res, "file_size")), 10, 64)
	if err != nil || fileSize < 0 {
		return nil, &Error{Code: "io_error", Message: "remote plugin returned invalid file_size"}
	}
	mtime, err := strconv.ParseInt(strings.TrimSpace(stringValue(res, "mtime")), 10, 64)
	if err != nil {
		return nil, &Error{Code: "io_error", Message: "remote plugin returned invalid mtime"}
	}
	out := &HashResponse{
		ResolvedPath:      resolvedPath,
		FileSize:          fileSize,
		Mtime:             mtime,
		ChecksumAlgorithm: algo,
	}
	switch algo {
	case ChecksumSHA256:
		sum := strings.ToLower(strings.TrimSpace(stringValue(res, "sha256")))
		if sum == "" {
			sum = strings.ToLower(strings.TrimSpace(stringValue(res, "checksum")))
		}
		if sum == "" {
			return nil, &Error{Code: "checksum_mismatch", Message: "remote plugin did not return sha256 digest"}
		}
		out.SHA256 = sum
		out.Checksum = sum
	case ChecksumMD5:
		sum := strings.ToLower(strings.TrimSpace(stringValue(res, "md5")))
		if sum == "" {
			sum = strings.ToLower(strings.TrimSpace(stringValue(res, "checksum")))
		}
		if sum == "" {
			return nil, &Error{Code: "checksum_mismatch", Message: "remote plugin did not return md5 digest"}
		}
		out.MD5 = sum
		out.Checksum = sum
	}
	return out, nil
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
	if err := ValidateTransferOptions(opts); err != nil {
		return nil, err
	}
	if !opts.ForceUnary && !createParents && opts.ResumeOffset <= 0 {
		if resp, handled, err := c.uploadReaderStream(ctx, remotePath, r, totalSize, opts, allowedRoots, onProgress); handled {
			return resp, err
		}
	}
	uploadID := strings.TrimSpace(opts.UploadID)
	if uploadID == "" {
		uploadID = randomHex(12)
	}
	overwriteFlag := boolFlag(opts.overwriteEnabled())
	hasher := newTransferHasher(opts.ChecksumAlgorithm)
	if _, _, _, err := c.resolveArtifact(ctx); err != nil {
		return nil, err
	}
	effectiveChunkSize := c.effectiveUploadChunkSize(opts.ChunkSize)
	buf := make([]byte, effectiveChunkSize)
	maxRetries := max(opts.ChunkMaxRetries, 0)
	baseBackoff := chunkRetryBaseBackoff(opts)
	_, canSeek := r.(io.ReadSeeker)

	var (
		offset        int64
		resumedFrom   int64
		chunks        int
		totalChunks   int
		retryCount    int
		remoteStarted bool
		committed     bool
		lastResolved  string
	)
	defer func() {
		if remoteStarted && !committed && !opts.DisableAutoAbort {
			c.abortUploadBestEffort(uploadID, allowedRoots)
		}
	}()

	reportProgress := func(reportedBytes, reportedTotal int64, doneChunks, allChunks int) {
		if onProgress == nil {
			return
		}
		onProgress(TransferProgress{
			TransferredBytes: reportedBytes,
			TotalBytes:       reportedTotal,
			CompletedChunks:  doneChunks,
			TotalChunks:      allChunks,
			RetryCount:       retryCount,
			ResumedFromBytes: resumedFrom,
		})
	}

	reportCheckpoint := func(off int64, doneChunks, allChunks int) {
		if opts.OnCheckpoint == nil {
			return
		}
		opts.OnCheckpoint(TransferCheckpoint{
			Offset:          off,
			TotalBytes:      totalSize,
			ResolvedPath:    lastResolved,
			UploadID:        uploadID,
			CompletedChunks: doneChunks,
			TotalChunks:     allChunks,
		})
	}

	startOffset := int64(0)
	probeSupported := false
	if opts.ResumeOffset > 0 && canSeek {
		var probeErr error
		startOffset, probeSupported, probeErr = c.resolveUploadResumeOffset(ctx, uploadID, totalSize, opts, allowedRoots, func() {
			retryCount++
			reportProgress(offset, totalSize, chunks, totalChunks)
		})
		if probeErr != nil {
			return nil, probeErr
		}
	}

	realignedOnce := false
	preparePosition := func(targetOff int64) error {
		pos, seekErr := seekUploadReaderToOffset(r, targetOff, hasher)
		if seekErr != nil {
			return seekErr
		}
		offset = pos
		resumedFrom = pos
		if pos > 0 {
			remoteStarted = true
			if opts.ResumeCompletedChunks > 0 && pos == opts.ResumeOffset {
				chunks = opts.ResumeCompletedChunks
			} else {
				chunks = calcTotalChunks(pos, effectiveChunkSize)
			}
			if totalSize >= 0 {
				totalChunks = calcResumedTotalChunks(chunks, totalSize-pos, effectiveChunkSize)
			} else {
				totalChunks = chunks
			}
			reportCheckpoint(offset, chunks, totalChunks)
			reportProgress(offset, totalSize, chunks, totalChunks)
		} else {
			chunks = 0
			totalChunks = 0
			if totalSize >= 0 {
				totalChunks = calcTotalChunks(totalSize, effectiveChunkSize)
			}
		}
		return nil
	}

	if err := preparePosition(startOffset); err != nil {
		return nil, err
	}

	readChunk := func() ([]byte, bool, error) {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		n, err := io.ReadFull(r, buf)
		if errors.Is(err, io.EOF) {
			return nil, true, nil
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			cp := make([]byte, n)
			copy(cp, buf[:n])
			return cp, true, nil
		}
		if err != nil {
			return nil, false, err
		}
		cp := make([]byte, n)
		copy(cp, buf[:n])
		return cp, false, nil
	}

	buildUploadResponse := func(res map[string]any, receivedBytes int64, sentChunks int, localSum string) (*UploadResponse, error) {
		resolvedPath := stringValue(res, "resolved_path")
		if resolvedPath == "" {
			resolvedPath = lastResolved
		}
		if err := checkResolvedAllowedRoots(resolvedPath, allowedRoots); err != nil {
			return nil, err
		}
		out := &UploadResponse{
			ResolvedPath:      resolvedPath,
			ReceivedBytes:     receivedBytes,
			ChecksumAlgorithm: opts.ChecksumAlgorithm,
			Chunks:            sentChunks,
			ResumedFromBytes:  resumedFrom,
			ChunkRetries:      retryCount,
		}
		switch opts.ChecksumAlgorithm {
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

	applyFinalChecksumArgs := func(args map[string]any) string {
		args["checksum_algo"] = []byte(opts.ChecksumAlgorithm)
		if hasher == nil {
			return ""
		}
		sum := hex.EncodeToString(hasher.Sum(nil))
		switch opts.ChecksumAlgorithm {
		case ChecksumSHA256:
			args["expected_sha256"] = []byte(sum)
		case ChecksumMD5:
			args["expected_md5"] = []byte(sum)
		}
		return sum
	}

	verifyCommittedAfterDrop := func(expectedSum string) (map[string]any, bool) {
		if opts.ChecksumAlgorithm == ChecksumNone || expectedSum == "" {
			return nil, false
		}
		hashResp, hashErr := c.HashFileContext(ctx, remotePath, opts.ChecksumAlgorithm, allowedRoots)
		if hashErr != nil || hashResp == nil {
			return nil, false
		}
		if opts.ChecksumAlgorithm == ChecksumSHA256 && hashResp.SHA256 == expectedSum {
			return map[string]any{
				"ok":            "1",
				"resolved_path": hashResp.ResolvedPath,
				"sha256":        hashResp.SHA256,
			}, true
		}
		if opts.ChecksumAlgorithm == ChecksumMD5 && hashResp.MD5 == expectedSum {
			return map[string]any{
				"ok":            "1",
				"resolved_path": hashResp.ResolvedPath,
				"md5":           hashResp.MD5,
			}, true
		}
		return nil, false
	}

	sendUploadFrame := func(frameOffset int64, frameChunk []byte, isLastFrame bool, timeoutMS uint32) (map[string]any, string, bool, int64, error) {
		curOffset := frameOffset
		curChunk := frameChunk
		wantAfter := frameOffset + int64(len(frameChunk))
		var localSum string
		var lastErr error

		for attempt := 0; attempt <= maxRetries; attempt++ {
			args := map[string]any{
				"action":         []byte("upload"),
				"path":           []byte(remotePath),
				"upload_id":      []byte(uploadID),
				"offset":         []byte(strconv.FormatInt(curOffset, 10)),
				"chunk":          curChunk,
				"is_last":        boolFlag(isLastFrame),
				"create_parents": boolFlag(createParents),
				"overwrite":      overwriteFlag,
			}
			if isLastFrame {
				localSum = applyFinalChecksumArgs(args)
			}
			remoteStarted = true
			res, err := c.execContextWithTimeout(ctx, args, allowedRoots, timeoutMS)
			if err == nil {
				if rp := stringValue(res, "resolved_path"); rp != "" {
					lastResolved = rp
				}
				return res, localSum, false, 0, nil
			}
			lastErr = err

			// Legacy plugin without probe support: realign once on initial resumed chunk mismatch.
			if attempt == 0 && !probeSupported && !realignedOnce && canSeek && resumedFrom > 0 && curOffset == resumedFrom {
				var fsErr *Error
				if errors.As(err, &fsErr) && fsErr.Code == "invalid_range" {
					if expOff, ok := parseExpectedUploadOffset(err); ok && expOff > 0 && (totalSize < 0 || expOff <= totalSize) {
						return nil, localSum, true, expOff, nil
					}
					return nil, localSum, true, 0, nil
				}
			}

			// If a retry hits invalid_range after a dropped response on an older plugin, detect already-persisted bytes.
			if attempt > 0 {
				if expOff, ok := parseExpectedUploadOffset(err); ok && expOff == wantAfter {
					if !isLastFrame {
						return map[string]any{"ok": "1", "resolved_path": lastResolved}, localSum, false, 0, nil
					}
					if len(curChunk) > 0 {
						curOffset = wantAfter
						curChunk = []byte{}
						continue
					}
				}
			}

			if !isRetryableChunkError(ctx, err) || attempt >= maxRetries {
				return nil, localSum, false, 0, err
			}

			retryCount++
			reportProgress(offset, totalSize, chunks, totalChunks)
			if waitErr := waitChunkRetryBackoff(ctx, baseBackoff, attempt); waitErr != nil {
				return nil, localSum, false, 0, waitErr
			}

			// Probe remote staging file before resending so a dropped response does not duplicate bytes.
			if len(curChunk) > 0 || isLastFrame {
				probe, pErr := c.QueryUploadOffsetContext(ctx, uploadID, allowedRoots)
				if pErr == nil && probe != nil && probe.Supported {
					probeSupported = true
					if probe.Exists && probe.ReceivedBytes == wantAfter {
						if !isLastFrame {
							return map[string]any{"ok": "1", "resolved_path": lastResolved}, localSum, false, 0, nil
						}
						if len(curChunk) > 0 {
							curOffset = wantAfter
							curChunk = []byte{}
						}
						continue
					}
					if !probe.Exists && isLastFrame {
						if verifiedRes, ok := verifyCommittedAfterDrop(localSum); ok {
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

	var lastRes map[string]any
	var finalLocalSum string

	for {
		cur, eof, err := readChunk()
		if err != nil {
			return nil, err
		}
		if cur == nil && eof {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			res, localSum, needRealign, realignOff, err := sendUploadFrame(offset, []byte{}, true, session.MaxTimeoutMS)
			if needRealign && !realignedOnce {
				realignedOnce = true
				if posErr := preparePosition(realignOff); posErr != nil {
					return nil, posErr
				}
				continue
			}
			if err != nil {
				return nil, err
			}
			committed = true
			if chunks == 0 {
				chunks = 1
			}
			reportCheckpoint(offset, chunks, chunks)
			reportProgress(offset, offset, chunks, chunks)
			return buildUploadResponse(res, offset, chunks, localSum)
		}

		for {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			var next []byte
			var nextEOF bool
			if !eof {
				next, nextEOF, err = readChunk()
				if err != nil {
					return nil, err
				}
			} else {
				nextEOF = true
			}
			isLast := (next == nil && nextEOF)
			if hasher != nil {
				hasher.Write(cur)
			}

			// Separate final checksum+commit into a dedicated frame for large files so chunk transfer time
			// does not eat into the remote hashing and cross-device commit timeout budget.
			separateFinalize := isLast && offset >= largeTransferSeparateHashThreshold
			timeoutMS := uint32(25000)
			if isLast && !separateFinalize {
				timeoutMS = session.MaxTimeoutMS
			}
			res, localSum, needRealign, realignOff, err := sendUploadFrame(offset, cur, isLast && !separateFinalize, timeoutMS)
			if needRealign && !realignedOnce {
				realignedOnce = true
				if posErr := preparePosition(realignOff); posErr != nil {
					return nil, posErr
				}
				break
			}
			if err != nil {
				return nil, err
			}
			if err := checkResolvedAllowedRoots(stringValue(res, "resolved_path"), allowedRoots); err != nil {
				return nil, err
			}
			if isLast && !separateFinalize {
				finalLocalSum = localSum
			}
			offset += int64(len(cur))
			chunks++
			lastRes = res
			reportCheckpoint(offset, chunks, max(totalChunks, chunks))

			if separateFinalize {
				finRes, finSum, _, _, err := sendUploadFrame(offset, []byte{}, true, session.MaxTimeoutMS)
				if err != nil {
					return nil, err
				}
				finalLocalSum = finSum
				lastRes = finRes
			}
			if isLast {
				committed = true
			}
			reportedTotal := totalSize
			reportedChunks := totalChunks
			if isLast {
				reportedTotal = offset
				reportedChunks = chunks
			} else if reportedChunks < chunks {
				reportedChunks = chunks
			}
			reportProgress(offset, reportedTotal, chunks, reportedChunks)
			if isLast {
				return buildUploadResponse(lastRes, offset, chunks, finalLocalSum)
			}
			cur = next
			eof = nextEOF
		}
	}
}

func (c *Client) UploadFileContext(ctx context.Context, remotePath, localPath string, createParents bool, chunkSize int, allowedRoots []string, onProgress func(sent, total int64)) (*UploadResponse, error) {
	if chunkSize <= 0 || chunkSize > MaxChunkSize {
		chunkSize = DefaultChunkSize
	}
	if chunkSize < MinChunkSize {
		chunkSize = MinChunkSize
	}
	var cb func(TransferProgress)
	if onProgress != nil {
		cb = func(p TransferProgress) {
			onProgress(p.TransferredBytes, p.TotalBytes)
		}
	}
	return c.UploadFileWithOptionsContext(ctx, remotePath, localPath, createParents, TransferOptions{
		ChunkSize:         chunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, allowedRoots, cb)
}

func (c *Client) UploadFileWithOptionsContext(ctx context.Context, remotePath, localPath string, createParents bool, opts TransferOptions, allowedRoots []string, onProgress func(TransferProgress)) (*UploadResponse, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return c.UploadReaderWithOptionsContext(ctx, remotePath, f, st.Size(), createParents, opts, allowedRoots, onProgress)
}

func (c *Client) DownloadToFileContext(ctx context.Context, remotePath, localDest string, chunkSize int, allowedRoots []string, onProgress func(got, total int64)) (*DownloadResponse, error) {
	if chunkSize <= 0 || chunkSize > MaxChunkSize {
		chunkSize = DefaultChunkSize
	}
	if chunkSize < MinChunkSize {
		chunkSize = MinChunkSize
	}
	var cb func(TransferProgress)
	if onProgress != nil {
		cb = func(p TransferProgress) {
			onProgress(p.TransferredBytes, p.TotalBytes)
		}
	}
	return c.DownloadToFileWithOptionsContext(ctx, remotePath, localDest, TransferOptions{
		ChunkSize:         chunkSize,
		ChecksumAlgorithm: ChecksumSHA256,
	}, allowedRoots, cb)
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
	baseBackoff := chunkRetryBaseBackoff(opts)
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		hashResp, hashErr := c.hashFileContextWithOptions(ctx, remotePath, opts.ChecksumAlgorithm, allowedRoots, forceUnary)
		if hashErr == nil {
			if hashResp.FileSize != expectedSize || hashResp.Mtime != expectedMtime {
				return "", "", &Error{Code: "io_error", Message: "remote file changed during chunked download"}
			}
			return hashResp.SHA256, hashResp.MD5, nil
		}
		var fe *Error
		if errors.As(hashErr, &fe) && (fe.Code == "invalid_argument" || fe.Code == "invalid_action") {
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
		if waitErr := waitChunkRetryBackoff(ctx, baseBackoff, attempt); waitErr != nil {
			return "", "", waitErr
		}
	}
	return "", "", lastErr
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

	resp, handled, fb, err := c.downloadToFileStream(ctx, remotePath, localDest, partPath, opts, allowedRoots, onProgress)
	if handled {
		return resp, err
	}

	hasher := newTransferHasher(opts.ChecksumAlgorithm)
	resumeReq := opts.ResumeOffset
	expectedSize := int64(-1)
	expectedMtime := int64(-1)
	resolvedPath := ""
	resumedChunks := 0
	resumedFrom := int64(0)
	forceUnary := false
	if fb != nil {
		forceUnary = fb.forceUnary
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

	preservePartAllowed := opts.PreservePartOnError && strings.TrimSpace(opts.PartFilePath) != ""
	finishOnErr := func(runErr error) {
		if preservePartAllowed && ctx.Err() == nil && IsResumableTransferError(runErr) && offset > 0 {
			_ = pf.Sync()
			_ = pf.Close()
			return
		}
		_ = pf.Close()
		_ = os.Remove(partPath)
	}
	finishClosedOnErr := func(runErr error) {
		if preservePartAllowed && ctx.Err() == nil && IsResumableTransferError(runErr) && offset > 0 {
			return
		}
		_ = os.Remove(partPath)
	}

	var remoteSha string
	var remoteMd5 string
	effectiveChunkSize := effectiveDownloadChunkSize(opts.ChunkSize)
	chunks := 0
	if offset > 0 {
		if resumedChunks > 0 {
			chunks = resumedChunks
		} else {
			chunks = calcTotalChunks(offset, effectiveChunkSize)
		}
	}
	maxRetries := max(opts.ChunkMaxRetries, 0)
	baseBackoff := chunkRetryBaseBackoff(opts)
	retryCount := 0
	deferSeparateHash := expectedSize > largeTransferSeparateHashThreshold && opts.ChecksumAlgorithm != ChecksumNone

	reportProgress := func(curTotalChunks int) {
		if onProgress == nil {
			return
		}
		onProgress(TransferProgress{
			TransferredBytes: offset,
			TotalBytes:       expectedSize,
			CompletedChunks:  chunks,
			TotalChunks:      curTotalChunks,
			RetryCount:       retryCount,
			ResumedFromBytes: resumedFrom,
		})
	}
	reportCheckpoint := func(curTotalChunks int) {
		if opts.OnCheckpoint == nil {
			return
		}
		opts.OnCheckpoint(TransferCheckpoint{
			Offset:          offset,
			TotalBytes:      expectedSize,
			FileMtime:       expectedMtime,
			ResolvedPath:    resolvedPath,
			PartFilePath:    partPath,
			CompletedChunks: chunks,
			TotalChunks:     curTotalChunks,
		})
	}

	if offset > 0 && expectedSize > 0 {
		curTotal := max(calcResumedTotalChunks(chunks, expectedSize-offset, effectiveChunkSize), chunks)
		reportCheckpoint(curTotal)
		reportProgress(curTotal)
	}

	resumedVerified := (fb != nil && fb.offset > 0)
	for {
		if err := ctx.Err(); err != nil {
			finishOnErr(err)
			return nil, err
		}
		if offset > 0 && expectedSize > 0 && offset == expectedSize {
			deferSeparateHash = opts.ChecksumAlgorithm != ChecksumNone
			break
		}

		var res map[string]any
		var chunkErr error
		for attempt := 0; attempt <= maxRetries; attempt++ {
			args := map[string]any{
				"action":     []byte("download"),
				"path":       []byte(remotePath),
				"offset":     []byte(strconv.FormatInt(offset, 10)),
				"chunk_size": []byte(strconv.Itoa(effectiveChunkSize)),
			}
			if !deferSeparateHash {
				switch opts.ChecksumAlgorithm {
				case ChecksumSHA256:
					args["with_sha256"] = []byte("1")
				case ChecksumMD5:
					args["with_md5"] = []byte("1")
				}
			}
			res, chunkErr = c.execContextWithOptions(ctx, args, allowedRoots, 25000, forceUnary)
			if chunkErr == nil {
				break
			}
			if ctx.Err() == nil && effectiveChunkSize > DefaultChunkSize && shouldDowngradeDownloadChunkSize(chunkErr) {
				effectiveChunkSize = DefaultChunkSize
				attempt--
				continue
			}
			if !isRetryableChunkError(ctx, chunkErr) || attempt >= maxRetries {
				finishOnErr(chunkErr)
				return nil, chunkErr
			}
			retryCount++
			curTotal := chunks
			if expectedSize >= 0 {
				curTotal = max(calcResumedTotalChunks(chunks, expectedSize-offset, effectiveChunkSize), chunks)
			}
			reportProgress(curTotal)
			if waitErr := waitChunkRetryBackoff(ctx, baseBackoff, attempt); waitErr != nil {
				finishOnErr(waitErr)
				return nil, waitErr
			}
		}

		fSize, parseErr := strconv.ParseInt(strings.TrimSpace(stringValue(res, "file_size")), 10, 64)
		if parseErr != nil || fSize < 0 {
			err := &Error{Code: "io_error", Message: "remote plugin returned invalid file_size"}
			finishOnErr(err)
			return nil, err
		}
		fMtime, parseErr := strconv.ParseInt(strings.TrimSpace(stringValue(res, "mtime")), 10, 64)
		if parseErr != nil {
			err := &Error{Code: "io_error", Message: "remote plugin returned invalid mtime"}
			finishOnErr(err)
			return nil, err
		}

		switch {
		case expectedSize < 0:
			expectedSize = fSize
			expectedMtime = fMtime
			resolvedPath = stringValue(res, "resolved_path")
			if err := checkResolvedAllowedRoots(resolvedPath, allowedRoots); err != nil {
				finishOnErr(err)
				return nil, err
			}
			if expectedSize > largeTransferSeparateHashThreshold && opts.ChecksumAlgorithm != ChecksumNone {
				deferSeparateHash = true
			}
			resumedVerified = true
		case fSize != expectedSize || fMtime != expectedMtime:
			if offset > 0 && !resumedVerified {
				// Remote file changed between failed attempt and resume: reset part file and restart cleanly from 0.
				if resetErr := resetDownloadPartFile(pf, hasher); resetErr != nil {
					finishOnErr(resetErr)
					return nil, resetErr
				}
				offset = 0
				resumedFrom = 0
				chunks = 0
				expectedSize = -1
				expectedMtime = -1
				resolvedPath = ""
				deferSeparateHash = false
				resumedVerified = true
				continue
			}
			err := &Error{Code: "io_error", Message: "remote file changed during chunked download"}
			finishOnErr(err)
			return nil, err
		case !resumedVerified:
			resolvedPath = stringValue(res, "resolved_path")
			if err := checkResolvedAllowedRoots(resolvedPath, allowedRoots); err != nil {
				finishOnErr(err)
				return nil, err
			}
			if expectedSize > largeTransferSeparateHashThreshold && opts.ChecksumAlgorithm != ChecksumNone {
				deferSeparateHash = true
			}
			resumedVerified = true
		}

		chunk := bytesValue(res, "chunk")
		if len(chunk) > 0 {
			if _, err := pf.Write(chunk); err != nil {
				finishOnErr(err)
				return nil, err
			}
			if hasher != nil {
				hasher.Write(chunk)
			}
			offset += int64(len(chunk))
		}
		chunks++
		curTotalChunks := max(calcResumedTotalChunks(chunks, expectedSize-offset, effectiveChunkSize), chunks)
		reportCheckpoint(curTotalChunks)
		reportProgress(curTotalChunks)
		if boolValue(res, "eof") {
			remoteSha = strings.ToLower(strings.TrimSpace(stringValue(res, "sha256")))
			remoteMd5 = strings.ToLower(strings.TrimSpace(stringValue(res, "md5")))
			break
		}
		if len(chunk) == 0 {
			err := &Error{Code: "io_error", Message: "empty non-eof download chunk"}
			finishOnErr(err)
			return nil, err
		}
	}

	if err := pf.Sync(); err != nil {
		finishOnErr(err)
		return nil, err
	}
	if err := pf.Close(); err != nil {
		finishClosedOnErr(err)
		return nil, err
	}

	if offset != expectedSize {
		_ = os.Remove(partPath)
		return nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("downloaded %d bytes, expected %d", offset, expectedSize)}
	}

	if (deferSeparateHash || (offset > 0 && resumedFrom > 0 && remoteSha == "" && remoteMd5 == "")) &&
		opts.ChecksumAlgorithm != ChecksumNone && remoteSha == "" && remoteMd5 == "" {
		var hashErr error
		remoteSha, remoteMd5, hashErr = c.fetchRemoteDownloadDigestWithRetry(
			ctx, remotePath, expectedSize, expectedMtime, opts, allowedRoots, forceUnary,
			func() {
				retryCount++
				reportProgress(chunks)
			},
		)
		if hashErr != nil {
			finishClosedOnErr(hashErr)
			return nil, hashErr
		}
	}

	out := &DownloadResponse{
		ResolvedPath:      resolvedPath,
		LocalPath:         localDest,
		FileSize:          expectedSize,
		Mtime:             expectedMtime,
		ChecksumAlgorithm: opts.ChecksumAlgorithm,
		Chunks:            chunks,
		ResumedFromBytes:  resumedFrom,
		ChunkRetries:      retryCount,
	}

	switch opts.ChecksumAlgorithm {
	case ChecksumSHA256:
		localSha := hex.EncodeToString(hasher.Sum(nil))
		if remoteSha == "" {
			_ = os.Remove(partPath)
			return nil, &Error{Code: "checksum_mismatch", Message: "remote plugin did not return sha256 digest"}
		}
		if remoteSha != localSha {
			_ = os.Remove(partPath)
			return nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("sha256 mismatch: remote=%s local=%s", remoteSha, localSha)}
		}
		out.SHA256 = localSha
		out.Checksum = localSha
		out.ChecksumVerified = true
	case ChecksumMD5:
		localMd5 := hex.EncodeToString(hasher.Sum(nil))
		if remoteMd5 == "" {
			_ = os.Remove(partPath)
			return nil, &Error{Code: "checksum_mismatch", Message: "remote plugin did not return md5 digest"}
		}
		if remoteMd5 != localMd5 {
			_ = os.Remove(partPath)
			return nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("md5 mismatch: remote=%s local=%s", remoteMd5, localMd5)}
		}
		out.MD5 = localMd5
		out.Checksum = localMd5
		out.ChecksumVerified = true
	case ChecksumNone:
		out.ChecksumVerified = false
	}

	if err := os.Rename(partPath, localDest); err != nil {
		_ = os.Remove(partPath)
		return nil, err
	}
	return out, nil
}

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
	var trErr *carrier.TransportError
	return errors.As(err, &trErr)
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

func (c *Client) downloadToFileStream(
	ctx context.Context,
	remotePath, localDest, partPath string,
	opts TransferOptions,
	allowedRoots []string,
	onProgress func(TransferProgress),
) (*DownloadResponse, bool, *downloadStreamFallback, error) {
	activeBefore := c.pc.ActiveTransport()
	var (
		stInfo *remoteFileStat
		st     *mux.Stream
		err    error
	)

	computeStreamResumeOffset := func(info *remoteFileStat) int64 {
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

	var startOffset int64
	if activeBefore != handshake.TransportUnaryHTTP {
		// Stat before opening fs.download on an already-upgraded stream so small metadata RPCs
		// are not head-of-line blocked behind initial download frames on a slow downlink.
		stInfo, err = c.statRemoteFileForStream(ctx, remotePath, allowedRoots)
		if err != nil {
			if ctx.Err() != nil {
				return nil, true, nil, ctx.Err()
			}
			return nil, false, &downloadStreamFallback{forceUnary: true}, nil
		}
		if stInfo.fileType == "dir" {
			return nil, true, nil, &Error{Code: "not_a_file", Message: "path is a directory"}
		}
		if err := checkResolvedAllowedRoots(stInfo.resolvedPath, allowedRoots); err != nil {
			return nil, true, nil, err
		}
		startOffset = computeStreamResumeOffset(stInfo)
		if startOffset == stInfo.fileSize && stInfo.fileSize > 0 {
			return nil, false, &downloadStreamFallback{
				offset:          startOffset,
				expectedSize:    stInfo.fileSize,
				expectedMtime:   stInfo.mtime,
				resolvedPath:    stInfo.resolvedPath,
				completedChunks: opts.ResumeCompletedChunks,
				resumedFrom:     startOffset,
				forceUnary:      false,
			}, nil
		}
		st, err = c.openDownloadStream(ctx, remotePath, startOffset, allowedRoots)
		if err != nil {
			if ctx.Err() != nil {
				return nil, true, nil, ctx.Err()
			}
			return nil, false, &downloadStreamFallback{forceUnary: true}, nil
		}
	} else {
		if opts.ResumeOffset > 0 {
			return nil, false, nil, nil
		}
		st, err = c.openDownloadStream(ctx, remotePath, 0, allowedRoots)
		if err != nil {
			if ctx.Err() != nil {
				return nil, true, nil, ctx.Err()
			}
			return nil, false, nil, nil
		}
		stInfo, err = c.statRemoteFileForStream(ctx, remotePath, allowedRoots)
		if err != nil {
			_ = st.Reset("stat_failed", "stat failed")
			if ctx.Err() != nil {
				return nil, true, nil, ctx.Err()
			}
			return nil, false, &downloadStreamFallback{forceUnary: true}, nil
		}
		if stInfo.fileType == "dir" {
			_ = st.Reset("not_a_file", "path is a directory")
			return nil, true, nil, &Error{Code: "not_a_file", Message: "path is a directory"}
		}
		if err := checkResolvedAllowedRoots(stInfo.resolvedPath, allowedRoots); err != nil {
			_ = st.Reset("permission_denied", err.Error())
			return nil, true, nil, err
		}
	}
	stopCancel := context.AfterFunc(ctx, func() {
		_ = st.Reset("canceled", "context canceled")
	})

	activeMode := c.pc.ActiveTransport()
	readChunk := func(stream *mux.Stream, buf []byte, timeout time.Duration) (int, error) {
		if timeout > 0 {
			_ = stream.SetReadDeadline(time.Now().Add(timeout))
		}
		return stream.Read(buf)
	}
	firstTimeout := c.chunkTimeout
	remaining := stInfo.fileSize - startOffset
	if activeMode == handshake.TransportHTTPDuplex && remaining > httpDuplexSlowFallbackMinFileSize {
		if firstTimeout <= 0 || firstTimeout > httpDuplexFirstChunkProbeTimeout {
			firstTimeout = httpDuplexFirstChunkProbeTimeout
		}
	}

	buf := make([]byte, mux.MaxStreamDataChunk)
	firstStart := time.Now()
	n, rErr := readChunk(st, buf, firstTimeout)
	if n == 0 && rErr != nil && !errors.Is(rErr, io.EOF) {
		stopCancel()
		if errors.Is(rErr, mux.ErrDeadlineExceeded) {
			_ = st.Reset("slow_stream", "stream first chunk timed out; falling back to unary")
		} else {
			_ = st.Close()
		}
		if ctx.Err() != nil {
			return nil, true, nil, ctx.Err()
		}
		var resetErr *mux.StreamResetError
		if errors.As(rErr, &resetErr) && (resetErr.Code == "stream_unsupported" || resetErr.Code == "plugin_not_staged" || resetErr.Code == "tunnel_unsupported") && c.hasPluginArtifact() {
			if payload, sha256Sum, entry, rerr := c.resolveArtifact(ctx); rerr == nil && len(payload) > 0 {
				if _, loadErr := c.pc.PluginLoad(ctx, session.PluginLoadRequest{
					PluginID:  PluginID,
					PluginVer: PluginVer,
					Payload:   payload,
					SHA256:    sha256Sum,
					Entry:     entry,
				}); loadErr == nil {
					st, err = c.openDownloadStream(ctx, remotePath, startOffset, allowedRoots)
					if err != nil {
						if ctx.Err() != nil {
							return nil, true, nil, ctx.Err()
						}
						return nil, false, &downloadStreamFallback{forceUnary: true}, nil
					}
					stopCancel = context.AfterFunc(ctx, func() {
						_ = st.Reset("canceled", "context canceled")
					})
					firstStart = time.Now()
					n, rErr = readChunk(st, buf, firstTimeout)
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
				return nil, true, nil, ctx.Err()
			}
			return nil, false, &downloadStreamFallback{forceUnary: true}, nil
		}
	}
	if activeMode == handshake.TransportHTTPDuplex &&
		remaining > httpDuplexSlowFallbackMinFileSize &&
		int64(n) < remaining &&
		!errors.Is(rErr, io.EOF) &&
		time.Since(firstStart) >= httpDuplexFirstChunkSlowThreshold {
		stopCancel()
		_ = st.Reset("slow_stream", "http_duplex downlink throttled; falling back to unary")
		return nil, false, &downloadStreamFallback{forceUnary: true}, nil
	}
	if int64(n) < remaining && !errors.Is(rErr, io.EOF) && remaining > mux.DefaultInitialWindow {
		st.ExpandReceiveWindow(mux.DefaultReceiveWindow)
	}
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

	finishOnErr := func(runErr error) {
		if preservePartAllowed && ctx.Err() == nil && IsResumableTransferError(runErr) && offset > 0 {
			_ = pf.Sync()
			_ = pf.Close()
			return
		}
		_ = pf.Close()
		_ = os.Remove(partPath)
	}
	finishClosedOnErr := func(runErr error) {
		if preservePartAllowed && ctx.Err() == nil && IsResumableTransferError(runErr) && offset > 0 {
			return
		}
		_ = os.Remove(partPath)
	}

	completedChunksFor := func(done bool) int {
		completed := calcTotalChunks(offset, opts.ChunkSize)
		if offset == 0 && !done {
			completed = 0
		}
		if done {
			return totalChunks
		}
		if completed > totalChunks {
			return totalChunks
		}
		return completed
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
		n, rErr = readChunk(st, buf, c.chunkTimeout)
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

	switch opts.ChecksumAlgorithm {
	case ChecksumSHA256:
		localSha := hex.EncodeToString(hasher.Sum(nil))
		if remoteSha == "" {
			_ = os.Remove(partPath)
			return nil, true, nil, &Error{Code: "checksum_mismatch", Message: "remote plugin did not return sha256 digest"}
		}
		if remoteSha != localSha {
			_ = os.Remove(partPath)
			return nil, true, nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("sha256 mismatch: remote=%s local=%s", remoteSha, localSha)}
		}
		out.SHA256 = localSha
		out.Checksum = localSha
		out.ChecksumVerified = true
	case ChecksumMD5:
		localMd5 := hex.EncodeToString(hasher.Sum(nil))
		if remoteMd5 == "" {
			_ = os.Remove(partPath)
			return nil, true, nil, &Error{Code: "checksum_mismatch", Message: "remote plugin did not return md5 digest"}
		}
		if remoteMd5 != localMd5 {
			_ = os.Remove(partPath)
			return nil, true, nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("md5 mismatch: remote=%s local=%s", remoteMd5, localMd5)}
		}
		out.MD5 = localMd5
		out.Checksum = localMd5
		out.ChecksumVerified = true
	case ChecksumNone:
		out.ChecksumVerified = false
	}

	reportProgress(true)
	if err := os.Rename(partPath, localDest); err != nil {
		_ = os.Remove(partPath)
		return nil, true, nil, err
	}
	return out, true, nil, nil
}

func (c *Client) supportsDeclarativeFS(ctx context.Context) bool {
	caps, err := c.pc.Capabilities(ctx)
	if err != nil || caps == nil {
		return false
	}
	return slices.Contains(caps.BuiltinAPIs, "fs.stat_read")
}

func (c *Client) callDeclarativeFS(ctx context.Context, args map[string]any, allowedRoots []string, timeout time.Duration) (map[string]any, bool, error) {
	if !c.supportsDeclarativeFS(ctx) {
		return nil, false, nil
	}
	callCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		callCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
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
		if ctx.Err() != nil {
			return nil, true, ctx.Err()
		}
		if sessErr, ok := errors.AsType[*session.SessionError](err); ok {
			switch sessErr.Code {
			case "unknown_api", "invalid_method", "unsupported", "capability_unsupported", "operation_denied":
				return nil, false, nil
			default:
				return nil, true, &Error{Code: sessErr.Code, Message: sessErr.Message}
			}
		}
		return nil, false, nil
	}
	return res, true, nil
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

func detectBinaryContent(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	if slices.Contains(data, 0) {
		return true
	}
	return !utf8.Valid(data)
}

func (c *Client) listViaDeclarativeAPI(ctx context.Context, req ListRequest, page, pageSize int) (*ListResponse, bool, error) {
	args := map[string]any{
		"action":    "list",
		"page":      page,
		"page_size": pageSize,
	}
	if req.Path != "" {
		args["path"] = req.Path
	}
	res, handled, err := c.callDeclarativeFS(ctx, args, req.AllowedRoots, c.chunkTimeout)
	if !handled || err != nil {
		return nil, handled, err
	}
	if _, hasEntries := res["entries"]; !hasEntries {
		return nil, false, nil
	}
	resolvedPath := stringValue(res, "resolved_path")
	if resolvedPath == "" {
		resolvedPath = stringValue(res, "path")
	}
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, true, err
	}
	var entries []Entry
	if raw := entriesJSON(res, "entries"); len(raw) > 0 {
		var ok bool
		entries, ok = parseDeclarativeEntries(raw)
		if !ok {
			return nil, false, nil
		}
	}
	if entries == nil {
		entries = []Entry{}
	}
	hasMore := boolValue(res, "has_more")
	if hasMore && c.hasPluginArtifact() {
		return nil, false, nil
	}
	if !hasMore && page == 1 && len(entries) > 1 {
		slices.SortStableFunc(entries, func(a, b Entry) int {
			aDir := a.Type == "dir"
			bDir := b.Type == "dir"
			if aDir != bDir {
				if aDir {
					return -1
				}
				return 1
			}
			return cmp.Compare(a.Name, b.Name)
		})
	}
	parentPath := stringValue(res, "parent_path")
	if parentPath == "" {
		parentPath = remoteParentPath(resolvedPath)
	}
	rp := int(intValue(res, "page"))
	if rp <= 0 {
		rp = page
	}
	rps := int(intValue(res, "page_size"))
	if rps <= 0 {
		rps = pageSize
	}
	return &ListResponse{
		ResolvedPath: resolvedPath,
		ParentPath:   parentPath,
		Total:        int(intValue(res, "total")),
		Page:         rp,
		PageSize:     rps,
		HasMore:      hasMore,
		Entries:      entries,
	}, true, nil
}

func (c *Client) readViaDeclarativeAPI(ctx context.Context, req ReadRequest) (*ReadResponse, bool, error) {
	limit := req.Limit
	if limit <= 0 {
		limit = 65536
	}
	args := map[string]any{
		"action": "read",
		"path":   req.Path,
		"offset": req.Offset,
		"limit":  limit,
	}
	res, handled, err := c.callDeclarativeFS(ctx, args, req.AllowedRoots, c.chunkTimeout)
	if !handled || err != nil {
		return nil, handled, err
	}
	if _, hasEntries := res["entries"]; hasEntries {
		if _, hasContent := res["content"]; !hasContent {
			return nil, true, &Error{Code: "not_a_file", Message: "path is a directory"}
		}
	}
	resolvedPath := stringValue(res, "resolved_path")
	if resolvedPath == "" {
		resolvedPath = stringValue(res, "path")
	}
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, true, err
	}
	fileSize, _ := strconv.ParseInt(stringValue(res, "file_size"), 10, 64)
	off, _ := strconv.ParseInt(stringValue(res, "offset"), 10, 64)
	nextOff, _ := strconv.ParseInt(stringValue(res, "next_offset"), 10, 64)
	content := bytesValue(res, "content")
	isBin := detectBinaryContent(content)
	if _, hasIsBinary := res["is_binary"]; hasIsBinary {
		isBin = boolValue(res, "is_binary")
	}
	encoding := stringValue(res, "encoding")
	if encoding == "" {
		if isBin {
			encoding = "binary"
		} else {
			encoding = "utf-8"
		}
	}
	out := &ReadResponse{
		ResolvedPath: resolvedPath,
		FileSize:     fileSize,
		Offset:       off,
		NextOffset:   nextOff,
		EOF:          boolValue(res, "eof"),
		IsBinary:     isBin,
		Encoding:     encoding,
		Content:      content,
		BytesRead:    len(content),
	}
	if isBin {
		hexCap := req.MaxBinaryHexBytes
		if hexCap <= 0 {
			hexCap = DefaultBinaryHexPreviewBytes
		}
		preview := content
		if len(preview) > hexCap {
			preview = preview[:hexCap]
		}
		out.ContentHex = hex.EncodeToString(preview)
	} else {
		out.ContentText = string(content)
	}
	return out, true, nil
}

func (c *Client) hashViaDeclarativeAPI(ctx context.Context, remotePath string, algo ChecksumAlgorithm, allowedRoots []string) (*HashResponse, bool, error) {
	timeout := c.chunkTimeout
	minTimeout := time.Duration(session.MaxTimeoutMS)*time.Millisecond + 5*time.Second
	if timeout > 0 && timeout < minTimeout {
		timeout = minTimeout
	}
	args := map[string]any{
		"action": "hash",
		"path":   remotePath,
	}
	res, handled, err := c.callDeclarativeFS(ctx, args, allowedRoots, timeout)
	if !handled || err != nil {
		return nil, handled, err
	}
	resolvedPath := stringValue(res, "resolved_path")
	if resolvedPath == "" {
		resolvedPath = stringValue(res, "path")
	}
	if err := checkResolvedAllowedRoots(resolvedPath, allowedRoots); err != nil {
		return nil, true, err
	}
	fileSizeStr := strings.TrimSpace(stringValue(res, "file_size"))
	if fileSizeStr == "" {
		fileSizeStr = strings.TrimSpace(stringValue(res, "size"))
	}
	fileSize, ok := parseDeclarativeInt64(fileSizeStr)
	if !ok || fileSize < 0 {
		return nil, false, nil
	}
	mtime, ok := parseDeclarativeInt64(strings.TrimSpace(stringValue(res, "mtime")))
	if !ok {
		return nil, false, nil
	}
	out := &HashResponse{
		ResolvedPath:      resolvedPath,
		FileSize:          fileSize,
		Mtime:             mtime,
		ChecksumAlgorithm: algo,
	}
	switch algo {
	case ChecksumSHA256:
		sum := strings.ToLower(strings.TrimSpace(stringValue(res, "sha256")))
		if sum == "" {
			return nil, false, nil
		}
		out.SHA256 = sum
		out.Checksum = sum
	case ChecksumMD5:
		sum := strings.ToLower(strings.TrimSpace(stringValue(res, "md5")))
		if sum == "" {
			return nil, false, nil
		}
		out.MD5 = sum
		out.Checksum = sum
	}
	return out, true, nil
}

func parseDeclarativeEntries(raw []byte) ([]Entry, bool) {
	var entries []Entry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, false
	}
	return entries, true
}

func parseDeclarativeInt64(raw string) (int64, bool) {
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func (c *Client) ensurePluginLoadedForStream(ctx context.Context) {
	if !c.hasPluginArtifact() {
		return
	}
	caps, err := c.pc.Capabilities(ctx)
	if err != nil || caps == nil {
		return
	}
	for _, cached := range caps.CachedPlugins {
		if strings.HasPrefix(cached, PluginID+"@") {
			return
		}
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
		var resetErr *mux.StreamResetError
		if errors.As(err, &resetErr) && !isUnsupportedUploadStreamErr(err) {
			return nil, true, mapUploadStreamError(ctx, err)
		}
		return nil, false, nil
	}
	stopCancel := context.AfterFunc(ctx, func() {
		_ = st.Reset("canceled", "context canceled")
	})
	defer func() {
		stopCancel()
		_ = st.Close()
	}()

	chunkSize := min(opts.ChunkSize, mux.MaxStreamDataChunk)
	buf := make([]byte, chunkSize)
	hasher := newTransferHasher(opts.ChecksumAlgorithm)
	totalChunks := 0
	if totalSize >= 0 {
		totalChunks = calcTotalChunks(totalSize, chunkSize)
	}
	var offset int64
	chunks := 0

	for {
		if err := ctx.Err(); err != nil {
			_ = st.Reset("canceled", "context canceled")
			return nil, true, err
		}
		n, readErr := io.ReadFull(r, buf)
		if n > 0 {
			if c.chunkTimeout > 0 {
				_ = st.SetWriteDeadline(time.Now().Add(c.chunkTimeout))
			}
			if _, wErr := st.Write(buf[:n]); wErr != nil {
				if tryFallback(wErr, offset+int64(n)) {
					return nil, false, nil
				}
				return nil, true, mapUploadStreamError(ctx, wErr)
			}
			if hasher != nil {
				hasher.Write(buf[:n])
			}
			offset += int64(n)
			chunks++
			if onProgress != nil {
				reportedChunks := max(totalChunks, chunks)
				onProgress(TransferProgress{
					TransferredBytes: offset,
					TotalBytes:       totalSize,
					CompletedChunks:  chunks,
					TotalChunks:      reportedChunks,
				})
			}
		}
		if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
			break
		}
		if readErr != nil {
			_ = st.Reset("read_failed", readErr.Error())
			return nil, true, readErr
		}
	}

	if err := st.CloseWrite(); err != nil {
		if tryFallback(err, offset) {
			return nil, false, nil
		}
		return nil, true, mapUploadStreamError(ctx, err)
	}

	drainBuf := make([]byte, 256)
	for {
		if c.chunkTimeout > 0 {
			_ = st.SetReadDeadline(time.Now().Add(c.chunkTimeout))
		}
		_, rErr := st.Read(drainBuf)
		if errors.Is(rErr, io.EOF) {
			break
		}
		if rErr != nil {
			if tryFallback(rErr, offset) {
				return nil, false, nil
			}
			return nil, true, mapUploadStreamError(ctx, rErr)
		}
	}

	if chunks == 0 {
		chunks = 1
	}
	out := &UploadResponse{
		ResolvedPath:      remotePath,
		ReceivedBytes:     offset,
		ChecksumAlgorithm: opts.ChecksumAlgorithm,
		Chunks:            chunks,
	}

	if opts.ChecksumAlgorithm != ChecksumNone {
		localSum := hex.EncodeToString(hasher.Sum(nil))
		hashResp, hashErr := c.HashFileContext(ctx, remotePath, opts.ChecksumAlgorithm, allowedRoots)
		if hashErr != nil {
			return nil, true, hashErr
		}
		out.ResolvedPath = hashResp.ResolvedPath
		switch opts.ChecksumAlgorithm {
		case ChecksumSHA256:
			if hashResp.SHA256 != localSum {
				return nil, true, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("sha256 mismatch: remote=%s local=%s", hashResp.SHA256, localSum)}
			}
			out.SHA256 = hashResp.SHA256
			out.Checksum = hashResp.SHA256
			out.ChecksumVerified = true
		case ChecksumMD5:
			if hashResp.MD5 != localSum {
				return nil, true, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("md5 mismatch: remote=%s local=%s", hashResp.MD5, localSum)}
			}
			out.MD5 = hashResp.MD5
			out.Checksum = hashResp.MD5
			out.ChecksumVerified = true
		}
	} else if stInfo, statErr := c.statRemoteFileForStream(ctx, remotePath, allowedRoots); statErr == nil && stInfo.resolvedPath != "" {
		if err := checkResolvedAllowedRoots(stInfo.resolvedPath, allowedRoots); err != nil {
			return nil, true, err
		}
		out.ResolvedPath = stInfo.resolvedPath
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

func isUnsupportedUploadStreamErr(err error) bool {
	var resetErr *mux.StreamResetError
	if !errors.As(err, &resetErr) {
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

func (c *Client) Delete(req DeleteRequest) (*DeleteResponse, error) {
	return c.DeleteContext(context.Background(), req)
}

func (c *Client) DeleteContext(ctx context.Context, req DeleteRequest) (*DeleteResponse, error) {
	if err := CheckAllowedRoots(req.Path, req.AllowedRoots); err != nil {
		return nil, err
	}
	args := map[string]any{
		"action":    []byte("delete"),
		"path":      []byte(req.Path),
		"recursive": boolFlag(req.Recursive),
	}
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := stringValue(res, "resolved_path")
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	cnt, _ := strconv.Atoi(stringValue(res, "deleted_count"))
	return &DeleteResponse{
		ResolvedPath: resolvedPath,
		DeletedCount: cnt,
	}, nil
}

func (c *Client) Mkdir(req MkdirRequest) (*MkdirResponse, error) {
	return c.MkdirContext(context.Background(), req)
}

func (c *Client) MkdirContext(ctx context.Context, req MkdirRequest) (*MkdirResponse, error) {
	if err := CheckAllowedRoots(req.Path, req.AllowedRoots); err != nil {
		return nil, err
	}
	args := map[string]any{
		"action":         []byte("mkdir"),
		"path":           []byte(req.Path),
		"create_parents": boolFlag(req.CreateParents),
	}
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := stringValue(res, "resolved_path")
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	return &MkdirResponse{
		ResolvedPath: resolvedPath,
	}, nil
}

func (c *Client) Rename(req RenameRequest) (*RenameResponse, error) {
	return c.RenameContext(context.Background(), req)
}

func (c *Client) RenameContext(ctx context.Context, req RenameRequest) (*RenameResponse, error) {
	if err := CheckAllowedRoots(req.Path, req.AllowedRoots); err != nil {
		return nil, err
	}
	if err := CheckAllowedRoots(req.NewPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	args := map[string]any{
		"action":    []byte("rename"),
		"path":      []byte(req.Path),
		"new_path":  []byte(req.NewPath),
		"overwrite": boolFlag(req.Overwrite),
	}
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := stringValue(res, "resolved_path")
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	return &RenameResponse{
		ResolvedPath: resolvedPath,
	}, nil
}

func (c *Client) Copy(req CopyRequest) (*CopyResponse, error) {
	return c.CopyContext(context.Background(), req)
}

func (c *Client) CopyContext(ctx context.Context, req CopyRequest) (*CopyResponse, error) {
	if strings.TrimSpace(req.Path) == "" || strings.TrimSpace(req.NewPath) == "" {
		return nil, &Error{Code: "invalid_argument", Message: "path and new_path are required"}
	}
	if err := CheckAllowedRoots(req.Path, req.AllowedRoots); err != nil {
		return nil, err
	}
	if err := CheckAllowedRoots(req.NewPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	recursive := true
	if req.Recursive != nil {
		recursive = *req.Recursive
	}
	args := map[string]any{
		"action":         []byte("copy"),
		"path":           []byte(req.Path),
		"new_path":       []byte(req.NewPath),
		"overwrite":      boolFlag(req.Overwrite),
		"recursive":      boolFlag(recursive),
		"create_parents": boolFlag(req.CreateParents),
	}
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := stringValue(res, "resolved_path")
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	return &CopyResponse{
		ResolvedPath: resolvedPath,
		CopiedFiles:  int(intValue(res, "copied_files")),
		CopiedDirs:   int(intValue(res, "copied_dirs")),
		BytesCopied:  intValue(res, "bytes_copied"),
	}, nil
}

// MaxPermissionBits covers Unix rwx bits plus setuid/setgid/sticky.
const MaxPermissionBits = 0o7777

// MaxUnixTimestampSeconds bounds editable timestamps to 9999-12-31T23:59:59Z so
// invalid millisecond/microsecond timestamps cannot overflow plugin runtimes.
const MaxUnixTimestampSeconds int64 = 253402300799

// ValidateSetAttributesRequest checks range and presence constraints before any
// remote call. Boundary checks for Path remain in SetAttributesContext.
func ValidateSetAttributesRequest(req SetAttributesRequest) error {
	if strings.TrimSpace(req.Path) == "" {
		return &Error{Code: "invalid_argument", Message: "path is required"}
	}
	if req.Mode == nil && req.Mtime == nil && req.Atime == nil {
		return &Error{Code: "invalid_argument", Message: "at least one of mode, mtime, or atime is required"}
	}
	if req.Mode != nil && (*req.Mode < 0 || *req.Mode > MaxPermissionBits) {
		return &Error{Code: "invalid_argument", Message: fmt.Sprintf("mode must be between 0 and %d", MaxPermissionBits)}
	}
	if req.Mtime != nil && (*req.Mtime < 0 || *req.Mtime > MaxUnixTimestampSeconds) {
		return &Error{Code: "invalid_argument", Message: "mtime is out of range"}
	}
	if req.Atime != nil && (*req.Atime < 0 || *req.Atime > MaxUnixTimestampSeconds) {
		return &Error{Code: "invalid_argument", Message: "atime is out of range"}
	}
	return nil
}

func (c *Client) SetAttributes(req SetAttributesRequest) (*SetAttributesResponse, error) {
	return c.SetAttributesContext(context.Background(), req)
}

// SetAttributesContext edits permission bits and timestamps through fs.manager
// action "setattr". Plugins apply exactly the provided values and report the
// observed post-change metadata; failures are surfaced as errors.
func (c *Client) SetAttributesContext(ctx context.Context, req SetAttributesRequest) (*SetAttributesResponse, error) {
	if err := CheckAllowedRoots(req.Path, req.AllowedRoots); err != nil {
		return nil, err
	}
	if err := ValidateSetAttributesRequest(req); err != nil {
		return nil, err
	}
	args := map[string]any{
		"action": []byte("setattr"),
		"path":   []byte(req.Path),
	}
	if req.Mode != nil {
		args["mode"] = []byte(strconv.Itoa(*req.Mode))
	}
	if req.Mtime != nil {
		args["mtime"] = []byte(strconv.FormatInt(*req.Mtime, 10))
	}
	if req.Atime != nil {
		args["atime"] = []byte(strconv.FormatInt(*req.Atime, 10))
	}
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := stringValue(res, "resolved_path")
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	return &SetAttributesResponse{
		ResolvedPath: resolvedPath,
		Mode:         int(intValue(res, "mode")),
		Mtime:        intValue(res, "mtime"),
		Atime:        intValue(res, "atime"),
	}, nil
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
	var fsErr *Error
	if errors.As(err, &fsErr) && fsErr.Code == "payload_too_large" {
		return true
	}
	var sessErr *session.SessionError
	if errors.As(err, &sessErr) && sessErr.Code == "payload_too_large" {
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
