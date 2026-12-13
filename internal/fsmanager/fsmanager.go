package fsmanager

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	PluginID         = "fs.manager"
	PluginVer        = "1.0.0"
	DefaultChunkSize = 256 * 1024
	MaxWriteBytes    = 512 * 1024
)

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
	Path         string   `json:"path"`
	Mode         string   `json:"mode"` // bytes | lines
	Offset       int64    `json:"offset"`
	StartLine    int      `json:"start_line"`
	Limit        int      `json:"limit"`
	AllowedRoots []string `json:"-"`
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
	ResolvedPath  string `json:"resolved_path"`
	ReceivedBytes int64  `json:"received_bytes"`
	SHA256        string `json:"sha256"`
	Chunks        int    `json:"chunks"`
}

type DownloadResponse struct {
	ResolvedPath string `json:"resolved_path"`
	LocalPath    string `json:"local_path"`
	FileSize     int64  `json:"file_size"`
	Mtime        int64  `json:"mtime"`
	SHA256       string `json:"sha256"`
	Chunks       int    `json:"chunks"`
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

// Client invokes fs.manager v1.0.0 over an nnep.PluginClient.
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
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	callCtx := ctx
	var cancel context.CancelFunc
	if c.chunkTimeout > 0 {
		callCtx, cancel = context.WithTimeout(ctx, c.chunkTimeout)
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
		TimeoutMS: 25000,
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

// CheckAllowedRoots enforces lexical path containment on the control plane before hitting the remote site.
func CheckAllowedRoots(targetPath string, allowedRoots []string) error {
	if len(allowedRoots) == 0 {
		return nil
	}
	if strings.TrimSpace(targetPath) == "" {
		return &Error{Code: "permission_denied", Message: "explicit path required when allowed_roots is configured"}
	}
	cleanTarget := cleanRemotePath(targetPath)
	if !strings.HasPrefix(cleanTarget, "/") && !(len(cleanTarget) >= 2 && cleanTarget[1] == ':') {
		return &Error{Code: "permission_denied", Message: "relative path rejected when allowed_roots is configured"}
	}
	for _, r := range allowedRoots {
		cleanRoot := cleanRemotePath(r)
		if cleanTarget == cleanRoot {
			return nil
		}
		prefix := cleanRoot
		if !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
		if strings.HasPrefix(cleanTarget, prefix) {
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
	cleaned := path.Clean(p)
	if len(cleaned) >= 2 && cleaned[1] == ':' && cleaned[0] >= 'a' && cleaned[0] <= 'z' {
		cleaned = strings.ToUpper(cleaned[:1]) + cleaned[1:]
	}
	return cleaned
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
	} else if strings.HasPrefix(destPath, "/") || strings.HasPrefix(destPath, `\`) {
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
		ResolvedPath: string(res["resolved_path"]),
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
	fileSize, _ := strconv.ParseInt(string(res["file_size"]), 10, 64)
	off, _ := strconv.ParseInt(string(res["offset"]), 10, 64)
	nextOff, _ := strconv.ParseInt(string(res["next_offset"]), 10, 64)
	isBin := string(res["is_binary"]) == "1"
	content := res["content"]
	out := &ReadResponse{
		ResolvedPath: string(res["resolved_path"]),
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
		preview := content
		if len(preview) > 256 {
			preview = preview[:256]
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
	bw, _ := strconv.ParseInt(string(res["bytes_written"]), 10, 64)
	mt, _ := strconv.ParseInt(string(res["mtime"]), 10, 64)
	return &WriteResponse{
		ResolvedPath: string(res["resolved_path"]),
		BytesWritten: bw,
		Mtime:        mt,
	}, nil
}

func (c *Client) UploadReaderContext(ctx context.Context, remotePath string, r io.Reader, totalSize int64, createParents bool, chunkSize int, allowedRoots []string, onProgress func(sent, total int64)) (*UploadResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := CheckAllowedRoots(remotePath, allowedRoots); err != nil {
		return nil, err
	}
	if chunkSize <= 0 || chunkSize > 1024*1024 {
		chunkSize = DefaultChunkSize
	}
	uploadID := randomHex(12)
	hasher := sha256.New()
	buf := make([]byte, chunkSize)
	var offset int64
	chunks := 0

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

	cur, eof, err := readChunk()
	if err != nil {
		return nil, err
	}
	if cur == nil && eof {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Empty file upload
		sum := hex.EncodeToString(hasher.Sum(nil))
		res, err := c.execContext(ctx, map[string][]byte{
			"action":          []byte("upload"),
			"path":            []byte(remotePath),
			"upload_id":       []byte(uploadID),
			"offset":          []byte("0"),
			"chunk":           []byte{},
			"is_last":         []byte("1"),
			"expected_sha256": []byte(sum),
			"create_parents":  boolFlag(createParents),
		}, allowedRoots)
		if err != nil {
			return nil, err
		}
		if onProgress != nil {
			onProgress(0, 0)
		}
		return &UploadResponse{
			ResolvedPath:  string(res["resolved_path"]),
			ReceivedBytes: 0,
			SHA256:        string(res["sha256"]),
			Chunks:        1,
		}, nil
	}

	var lastRes map[string][]byte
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
		hasher.Write(cur)

		args := map[string][]byte{
			"action":         []byte("upload"),
			"path":           []byte(remotePath),
			"upload_id":      []byte(uploadID),
			"offset":         []byte(strconv.FormatInt(offset, 10)),
			"chunk":          cur,
			"is_last":        boolFlag(isLast),
			"create_parents": boolFlag(createParents),
		}
		if isLast {
			args["expected_sha256"] = []byte(hex.EncodeToString(hasher.Sum(nil)))
		}
		res, err := c.execContext(ctx, args, allowedRoots)
		if err != nil {
			return nil, err
		}
		offset += int64(len(cur))
		chunks++
		lastRes = res
		if onProgress != nil {
			onProgress(offset, totalSize)
		}
		if isLast {
			break
		}
		cur = next
		eof = nextEOF
	}

	return &UploadResponse{
		ResolvedPath:  string(lastRes["resolved_path"]),
		ReceivedBytes: offset,
		SHA256:        string(lastRes["sha256"]),
		Chunks:        chunks,
	}, nil
}

func (c *Client) UploadFileContext(ctx context.Context, remotePath, localPath string, createParents bool, chunkSize int, allowedRoots []string, onProgress func(sent, total int64)) (*UploadResponse, error) {
	f, err := os.Open(localPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return c.UploadReaderContext(ctx, remotePath, f, st.Size(), createParents, chunkSize, allowedRoots, onProgress)
}

func (c *Client) DownloadToFileContext(ctx context.Context, remotePath, localDest string, chunkSize int, allowedRoots []string, onProgress func(got, total int64)) (*DownloadResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := CheckAllowedRoots(remotePath, allowedRoots); err != nil {
		return nil, err
	}
	if chunkSize <= 0 || chunkSize > 1024*1024 {
		chunkSize = DefaultChunkSize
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

	hasher := sha256.New()
	var offset int64
	var expectedSize int64 = -1
	var expectedMtime int64 = -1
	var resolvedPath string
	var remoteSha string
	chunks := 0

	for {
		if err := ctx.Err(); err != nil {
			cleanup()
			return nil, err
		}
		res, err := c.execContext(ctx, map[string][]byte{
			"action":      []byte("download"),
			"path":        []byte(remotePath),
			"offset":      []byte(strconv.FormatInt(offset, 10)),
			"chunk_size":  []byte(strconv.Itoa(chunkSize)),
			"with_sha256": []byte("1"),
		}, allowedRoots)
		if err != nil {
			cleanup()
			return nil, err
		}
		fSize, _ := strconv.ParseInt(string(res["file_size"]), 10, 64)
		fMtime, _ := strconv.ParseInt(string(res["mtime"]), 10, 64)
		if expectedSize < 0 {
			expectedSize = fSize
			expectedMtime = fMtime
			resolvedPath = string(res["resolved_path"])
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
			hasher.Write(chunk)
			offset += int64(len(chunk))
		}
		chunks++
		if onProgress != nil {
			onProgress(offset, expectedSize)
		}
		if string(res["eof"]) == "1" {
			remoteSha = strings.ToLower(string(res["sha256"]))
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

	localSha := hex.EncodeToString(hasher.Sum(nil))
	if offset != expectedSize {
		_ = os.Remove(partPath)
		return nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("downloaded %d bytes, expected %d", offset, expectedSize)}
	}
	if remoteSha != "" && remoteSha != localSha {
		_ = os.Remove(partPath)
		return nil, &Error{Code: "checksum_mismatch", Message: fmt.Sprintf("sha256 mismatch: remote=%s local=%s", remoteSha, localSha)}
	}
	if err := os.Rename(partPath, localDest); err != nil {
		_ = os.Remove(partPath)
		return nil, err
	}
	return &DownloadResponse{
		ResolvedPath: resolvedPath,
		LocalPath:    localDest,
		FileSize:     expectedSize,
		Mtime:        expectedMtime,
		SHA256:       localSha,
		Chunks:       chunks,
	}, nil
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
	cnt, _ := strconv.Atoi(string(res["deleted_count"]))
	return &DeleteResponse{
		ResolvedPath: string(res["resolved_path"]),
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
	return &MkdirResponse{
		ResolvedPath: string(res["resolved_path"]),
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
	return &RenameResponse{
		ResolvedPath: string(res["resolved_path"]),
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
