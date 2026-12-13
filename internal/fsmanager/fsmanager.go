package fsmanager

import (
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
	"strconv"
	"strings"
	"time"

	"noone/internal/nnep"
)

const (
	PluginID                     = "fs.manager"
	PluginVer                    = "1.1.0"
	MinChunkSize                 = 1024
	DefaultChunkSize             = 256 * 1024
	MaxChunkSize                 = 1024 * 1024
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
	ChunkSize         int
	ChecksumAlgorithm ChecksumAlgorithm
	UploadID          string
	Overwrite         *bool
	DisableAutoAbort  bool
}

func (o TransferOptions) overwriteEnabled() bool {
	return o.Overwrite == nil || *o.Overwrite
}

type TransferProgress struct {
	TransferredBytes int64
	TotalBytes       int64
	CompletedChunks  int
	TotalChunks      int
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

type Entry struct {
	Name          string `json:"name"`
	Path          string `json:"path"`
	Type          string `json:"type"` // dir | file | symlink | other
	Size          int64  `json:"size"`
	Mtime         int64  `json:"mtime"`
	Readable      bool   `json:"readable"`
	Writable      bool   `json:"writable"`
	SymlinkTarget string `json:"symlink_target,omitempty"`
}

type ListRequest struct {
	Path         string   `json:"path"`
	Page         int      `json:"page"`
	PageSize     int      `json:"page_size"`
	Sort         string   `json:"sort"`  // name | mtime | size
	Order        string   `json:"order"` // asc | desc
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

// Client invokes fs.manager v1.1.0 over an nnep.PluginClient.
type Client struct {
	pc           *nnep.PluginClient
	payload      []byte
	sha256       []byte
	entry        string
	chunkTimeout time.Duration
}

func NewClient(pc *nnep.PluginClient, payload []byte, entry string) *Client {
	return NewClientWithTimeout(pc, payload, entry, 0)
}

// NewClientWithTimeout binds a per-request/per-chunk timeout so multi-chunk transfers are not bounded by a single request timeout.
func NewClientWithTimeout(pc *nnep.PluginClient, payload []byte, entry string, chunkTimeout time.Duration) *Client {
	return &Client{
		pc:           pc,
		payload:      payload,
		sha256:       nnep.ComputePluginSHA256(payload),
		entry:        entry,
		chunkTimeout: chunkTimeout,
	}
}

func (c *Client) execContext(ctx context.Context, args map[string][]byte, allowedRoots []string) (map[string][]byte, error) {
	return c.execContextWithTimeout(ctx, args, allowedRoots, 25000)
}

func (c *Client) execContextWithTimeout(ctx context.Context, args map[string][]byte, allowedRoots []string, pluginTimeoutMS uint32) (map[string][]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pluginTimeoutMS == 0 || pluginTimeoutMS > nnep.MaxTimeoutMS {
		pluginTimeoutMS = nnep.MaxTimeoutMS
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
	if len(allowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(allowedRoots, "\n"))
	}
	resp, err := c.pc.InvokePluginContext(callCtx, nnep.PluginExecRequest{
		PluginID:  PluginID,
		PluginVer: PluginVer,
		Payload:   c.payload,
		SHA256:    c.sha256,
		Entry:     c.entry,
		Args:      args,
		TimeoutMS: pluginTimeoutMS,
	}, uint32(time.Now().Unix()))
	if err != nil {
		return nil, err
	}
	if string(resp.Result["ok"]) != "1" {
		code := string(resp.Result["error_code"])
		if code == "" {
			code = "io_error"
		}
		return nil, &Error{
			Code:    code,
			Message: string(resp.Result["error_message"]),
		}
	}
	return resp.Result, nil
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
	if filepath.IsAbs(destPath) {
		candidate = filepath.Clean(destPath)
	} else if strings.HasPrefix(destPath, "/") || strings.HasPrefix(destPath, `\`) || isWindowsDrivePath(destPath) {
		return "", &Error{Code: "permission_denied", Message: "local destination escapes workspace download directory"}
	} else {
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
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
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
	args := map[string][]byte{
		"action":    []byte("list"),
		"page":      []byte(strconv.Itoa(page)),
		"page_size": []byte(strconv.Itoa(pageSize)),
		"sort":      []byte(sortBy),
		"order":     []byte(order),
	}
	if req.Path != "" {
		args["path"] = []byte(req.Path)
	}
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := string(res["resolved_path"])
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	var entries []Entry
	if raw := res["entries"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &entries); err != nil {
			return nil, fmt.Errorf("decode entries: %w", err)
		}
	}
	if entries == nil {
		entries = []Entry{}
	}
	total, _ := strconv.Atoi(string(res["total"]))
	rp, _ := strconv.Atoi(string(res["page"]))
	rps, _ := strconv.Atoi(string(res["page_size"]))
	return &ListResponse{
		ResolvedPath: resolvedPath,
		ParentPath:   string(res["parent_path"]),
		Total:        total,
		Page:         rp,
		PageSize:     rps,
		HasMore:      string(res["has_more"]) == "1",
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
	args := map[string][]byte{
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
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := string(res["resolved_path"])
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	fileSize, _ := strconv.ParseInt(string(res["file_size"]), 10, 64)
	off, _ := strconv.ParseInt(string(res["offset"]), 10, 64)
	nextOff, _ := strconv.ParseInt(string(res["next_offset"]), 10, 64)
	isBin := string(res["is_binary"]) == "1"
	content := res["content"]
	out := &ReadResponse{
		ResolvedPath: resolvedPath,
		FileSize:     fileSize,
		Offset:       off,
		NextOffset:   nextOff,
		EOF:          string(res["eof"]) == "1",
		IsBinary:     isBin,
		Encoding:     string(res["encoding"]),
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
	args := map[string][]byte{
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
	resolvedPath := string(res["resolved_path"])
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	bw, _ := strconv.ParseInt(string(res["bytes_written"]), 10, 64)
	mt, _ := strconv.ParseInt(string(res["mtime"]), 10, 64)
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
	_, err := c.execContext(ctx, map[string][]byte{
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
	if err := CheckAllowedRoots(remotePath, allowedRoots); err != nil {
		return nil, err
	}
	if algo != ChecksumSHA256 && algo != ChecksumMD5 {
		return nil, &Error{Code: "invalid_argument", Message: fmt.Sprintf("unsupported checksum_algorithm %q for hash", algo)}
	}
	res, err := c.execContextWithTimeout(ctx, map[string][]byte{
		"action": []byte("hash"),
		"path":   []byte(remotePath),
		"algo":   []byte(algo),
	}, allowedRoots, nnep.MaxTimeoutMS)
	if err != nil {
		return nil, err
	}
	resolvedPath := string(res["resolved_path"])
	if err := checkResolvedAllowedRoots(resolvedPath, allowedRoots); err != nil {
		return nil, err
	}
	fileSize, err := strconv.ParseInt(strings.TrimSpace(string(res["file_size"])), 10, 64)
	if err != nil || fileSize < 0 {
		return nil, &Error{Code: "io_error", Message: "remote plugin returned invalid file_size"}
	}
	mtime, err := strconv.ParseInt(strings.TrimSpace(string(res["mtime"])), 10, 64)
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
		sum := strings.ToLower(strings.TrimSpace(string(res["sha256"])))
		if sum == "" {
			sum = strings.ToLower(strings.TrimSpace(string(res["checksum"])))
		}
		if sum == "" {
			return nil, &Error{Code: "checksum_mismatch", Message: "remote plugin did not return sha256 digest"}
		}
		out.SHA256 = sum
		out.Checksum = sum
	case ChecksumMD5:
		sum := strings.ToLower(strings.TrimSpace(string(res["md5"])))
		if sum == "" {
			sum = strings.ToLower(strings.TrimSpace(string(res["checksum"])))
		}
		if sum == "" {
			return nil, &Error{Code: "checksum_mismatch", Message: "remote plugin did not return md5 digest"}
		}
		out.MD5 = sum
		out.Checksum = sum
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
	if err := ValidateTransferOptions(opts); err != nil {
		return nil, err
	}
	uploadID := strings.TrimSpace(opts.UploadID)
	if uploadID == "" {
		uploadID = randomHex(12)
	}
	overwriteFlag := boolFlag(opts.overwriteEnabled())
	hasher := newTransferHasher(opts.ChecksumAlgorithm)
	buf := make([]byte, opts.ChunkSize)
	totalChunks := 0
	if totalSize >= 0 {
		totalChunks = calcTotalChunks(totalSize, opts.ChunkSize)
	}
	var offset int64
	chunks := 0
	remoteStarted := false
	committed := false
	defer func() {
		if remoteStarted && !committed && !opts.DisableAutoAbort {
			c.abortUploadBestEffort(uploadID, allowedRoots)
		}
	}()

	// Read-ahead one chunk so we know accurately which chunk is_last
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

	buildUploadResponse := func(res map[string][]byte, receivedBytes int64, sentChunks int, localSum string) (*UploadResponse, error) {
		resolvedPath := string(res["resolved_path"])
		if err := checkResolvedAllowedRoots(resolvedPath, allowedRoots); err != nil {
			return nil, err
		}
		out := &UploadResponse{
			ResolvedPath:      resolvedPath,
			ReceivedBytes:     receivedBytes,
			ChecksumAlgorithm: opts.ChecksumAlgorithm,
			Chunks:            sentChunks,
		}
		switch opts.ChecksumAlgorithm {
		case ChecksumSHA256:
			remoteSha := strings.ToLower(strings.TrimSpace(string(res["sha256"])))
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
			remoteMd5 := strings.ToLower(strings.TrimSpace(string(res["md5"])))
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

	applyFinalChecksumArgs := func(args map[string][]byte) string {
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

	cur, eof, err := readChunk()
	if err != nil {
		return nil, err
	}
	if cur == nil && eof {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		args := map[string][]byte{
			"action":         []byte("upload"),
			"path":           []byte(remotePath),
			"upload_id":      []byte(uploadID),
			"offset":         []byte("0"),
			"chunk":          []byte{},
			"is_last":        []byte("1"),
			"create_parents": boolFlag(createParents),
			"overwrite":      overwriteFlag,
		}
		localSum := applyFinalChecksumArgs(args)
		remoteStarted = true
		res, err := c.execContextWithTimeout(ctx, args, allowedRoots, nnep.MaxTimeoutMS)
		if err != nil {
			return nil, err
		}
		committed = true
		if onProgress != nil {
			onProgress(TransferProgress{
				TransferredBytes: 0,
				TotalBytes:       0,
				CompletedChunks:  1,
				TotalChunks:      1,
			})
		}
		return buildUploadResponse(res, 0, 1, localSum)
	}

	var lastRes map[string][]byte
	var finalLocalSum string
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
		args := map[string][]byte{
			"action":         []byte("upload"),
			"path":           []byte(remotePath),
			"upload_id":      []byte(uploadID),
			"offset":         []byte(strconv.FormatInt(offset, 10)),
			"chunk":          cur,
			"is_last":        boolFlag(isLast && !separateFinalize),
			"create_parents": boolFlag(createParents),
			"overwrite":      overwriteFlag,
		}
		timeoutMS := uint32(25000)
		if isLast && !separateFinalize {
			finalLocalSum = applyFinalChecksumArgs(args)
			timeoutMS = nnep.MaxTimeoutMS
		}
		remoteStarted = true
		res, err := c.execContextWithTimeout(ctx, args, allowedRoots, timeoutMS)
		if err != nil {
			return nil, err
		}
		if err := checkResolvedAllowedRoots(string(res["resolved_path"]), allowedRoots); err != nil {
			return nil, err
		}
		offset += int64(len(cur))
		chunks++
		lastRes = res
		if separateFinalize {
			finArgs := map[string][]byte{
				"action":         []byte("upload"),
				"path":           []byte(remotePath),
				"upload_id":      []byte(uploadID),
				"offset":         []byte(strconv.FormatInt(offset, 10)),
				"chunk":          []byte{},
				"is_last":        []byte("1"),
				"create_parents": boolFlag(createParents),
				"overwrite":      overwriteFlag,
			}
			finalLocalSum = applyFinalChecksumArgs(finArgs)
			finRes, err := c.execContextWithTimeout(ctx, finArgs, allowedRoots, nnep.MaxTimeoutMS)
			if err != nil {
				return nil, err
			}
			lastRes = finRes
		}
		if isLast {
			committed = true
		}
		if onProgress != nil {
			reportedTotal := totalSize
			reportedChunks := totalChunks
			if isLast {
				reportedTotal = offset
				reportedChunks = chunks
			} else if reportedChunks < chunks {
				reportedChunks = chunks
			}
			onProgress(TransferProgress{
				TransferredBytes: offset,
				TotalBytes:       reportedTotal,
				CompletedChunks:  chunks,
				TotalChunks:      reportedChunks,
			})
		}
		if isLast {
			break
		}
		cur = next
		eof = nextEOF
	}

	return buildUploadResponse(lastRes, offset, chunks, finalLocalSum)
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
	partPath := localDest + ".part." + randomHex(8)
	pf, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	cleanup := func() {
		_ = pf.Close()
		_ = os.Remove(partPath)
	}

	hasher := newTransferHasher(opts.ChecksumAlgorithm)
	var offset int64
	var expectedSize int64 = -1
	var expectedMtime int64 = -1
	var resolvedPath string
	var remoteSha string
	var remoteMd5 string
	chunks := 0

	deferSeparateHash := false
	for {
		if err := ctx.Err(); err != nil {
			cleanup()
			return nil, err
		}
		args := map[string][]byte{
			"action":     []byte("download"),
			"path":       []byte(remotePath),
			"offset":     []byte(strconv.FormatInt(offset, 10)),
			"chunk_size": []byte(strconv.Itoa(opts.ChunkSize)),
		}
		if !deferSeparateHash {
			switch opts.ChecksumAlgorithm {
			case ChecksumSHA256:
				args["with_sha256"] = []byte("1")
			case ChecksumMD5:
				args["with_md5"] = []byte("1")
			}
		}
		res, err := c.execContext(ctx, args, allowedRoots)
		if err != nil {
			cleanup()
			return nil, err
		}
		fSize, parseErr := strconv.ParseInt(strings.TrimSpace(string(res["file_size"])), 10, 64)
		if parseErr != nil || fSize < 0 {
			cleanup()
			return nil, &Error{Code: "io_error", Message: "remote plugin returned invalid file_size"}
		}
		fMtime, parseErr := strconv.ParseInt(strings.TrimSpace(string(res["mtime"])), 10, 64)
		if parseErr != nil {
			cleanup()
			return nil, &Error{Code: "io_error", Message: "remote plugin returned invalid mtime"}
		}
		if expectedSize < 0 {
			expectedSize = fSize
			expectedMtime = fMtime
			resolvedPath = string(res["resolved_path"])
			if err := checkResolvedAllowedRoots(resolvedPath, allowedRoots); err != nil {
				cleanup()
				return nil, err
			}
			if expectedSize > largeTransferSeparateHashThreshold && opts.ChecksumAlgorithm != ChecksumNone {
				deferSeparateHash = true
			}
		} else if fSize != expectedSize || fMtime != expectedMtime {
			cleanup()
			return nil, &Error{Code: "io_error", Message: "remote file changed during chunked download"}
		}

		chunk := res["chunk"]
		if len(chunk) > 0 {
			if _, err := pf.Write(chunk); err != nil {
				cleanup()
				return nil, err
			}
			if hasher != nil {
				hasher.Write(chunk)
			}
			offset += int64(len(chunk))
		}
		chunks++
		if onProgress != nil {
			totalChunks := calcTotalChunks(expectedSize, opts.ChunkSize)
			if totalChunks < chunks {
				totalChunks = chunks
			}
			onProgress(TransferProgress{
				TransferredBytes: offset,
				TotalBytes:       expectedSize,
				CompletedChunks:  chunks,
				TotalChunks:      totalChunks,
			})
		}
		if string(res["eof"]) == "1" {
			remoteSha = strings.ToLower(strings.TrimSpace(string(res["sha256"])))
			remoteMd5 = strings.ToLower(strings.TrimSpace(string(res["md5"])))
			break
		}
		if len(chunk) == 0 {
			cleanup()
			return nil, &Error{Code: "io_error", Message: "empty non-eof download chunk"}
		}
	}

	if err := pf.Sync(); err != nil {
		cleanup()
		return nil, err
	}
	if err := pf.Close(); err != nil {
		_ = os.Remove(partPath)
		return nil, err
	}

	if offset != expectedSize {
		_ = os.Remove(partPath)
		return nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("downloaded %d bytes, expected %d", offset, expectedSize)}
	}

	if deferSeparateHash && opts.ChecksumAlgorithm != ChecksumNone && remoteSha == "" && remoteMd5 == "" {
		hashResp, hashErr := c.HashFileContext(ctx, remotePath, opts.ChecksumAlgorithm, allowedRoots)
		if hashErr != nil {
			var fe *Error
			if errors.As(hashErr, &fe) && (fe.Code == "invalid_argument" || fe.Code == "invalid_action") {
				// Fallback for older plugins without dedicated hash action: request trailing 0-byte EOF chunk with digest.
				fbArgs := map[string][]byte{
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
				fbRes, fbErr := c.execContextWithTimeout(ctx, fbArgs, allowedRoots, nnep.MaxTimeoutMS)
				if fbErr != nil {
					_ = os.Remove(partPath)
					return nil, fbErr
				}
				fbSize, sizeErr := strconv.ParseInt(strings.TrimSpace(string(fbRes["file_size"])), 10, 64)
				fbMtime, mtimeErr := strconv.ParseInt(strings.TrimSpace(string(fbRes["mtime"])), 10, 64)
				if sizeErr != nil || mtimeErr != nil || fbSize != expectedSize || fbMtime != expectedMtime {
					_ = os.Remove(partPath)
					return nil, &Error{Code: "io_error", Message: "remote file changed during chunked download"}
				}
				remoteSha = strings.ToLower(strings.TrimSpace(string(fbRes["sha256"])))
				remoteMd5 = strings.ToLower(strings.TrimSpace(string(fbRes["md5"])))
			} else {
				_ = os.Remove(partPath)
				return nil, hashErr
			}
		} else {
			if hashResp.FileSize != expectedSize || hashResp.Mtime != expectedMtime {
				_ = os.Remove(partPath)
				return nil, &Error{Code: "io_error", Message: "remote file changed during chunked download"}
			}
			remoteSha = hashResp.SHA256
			remoteMd5 = hashResp.MD5
		}
	}

	out := &DownloadResponse{
		ResolvedPath:      resolvedPath,
		LocalPath:         localDest,
		FileSize:          expectedSize,
		Mtime:             expectedMtime,
		ChecksumAlgorithm: opts.ChecksumAlgorithm,
		Chunks:            chunks,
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

func (c *Client) Delete(req DeleteRequest) (*DeleteResponse, error) {
	return c.DeleteContext(context.Background(), req)
}

func (c *Client) DeleteContext(ctx context.Context, req DeleteRequest) (*DeleteResponse, error) {
	if err := CheckAllowedRoots(req.Path, req.AllowedRoots); err != nil {
		return nil, err
	}
	args := map[string][]byte{
		"action":    []byte("delete"),
		"path":      []byte(req.Path),
		"recursive": boolFlag(req.Recursive),
	}
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := string(res["resolved_path"])
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	cnt, _ := strconv.Atoi(string(res["deleted_count"]))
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
	args := map[string][]byte{
		"action":         []byte("mkdir"),
		"path":           []byte(req.Path),
		"create_parents": boolFlag(req.CreateParents),
	}
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := string(res["resolved_path"])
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
	args := map[string][]byte{
		"action":    []byte("rename"),
		"path":      []byte(req.Path),
		"new_path":  []byte(req.NewPath),
		"overwrite": boolFlag(req.Overwrite),
	}
	res, err := c.execContext(ctx, args, req.AllowedRoots)
	if err != nil {
		return nil, err
	}
	resolvedPath := string(res["resolved_path"])
	if err := checkResolvedAllowedRoots(resolvedPath, req.AllowedRoots); err != nil {
		return nil, err
	}
	return &RenameResponse{
		ResolvedPath: resolvedPath,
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
