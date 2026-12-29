package fsmanager

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/carrier"
	"noone/internal/comm/session"
)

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

func HasTraversalSegment(p string) bool {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return false
	}
	return slices.Contains(strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == '/' || r == '\\'
	}), "..")
}

func rejectTraversalPath(field, p string) error {
	if HasTraversalSegment(p) {
		return &Error{Code: "invalid_argument", Message: fmt.Sprintf("%s must not contain path traversal segments (..)", field)}
	}
	return nil
}

func (c *Client) Write(req WriteRequest) (*WriteResponse, error) {
	return c.WriteContext(context.Background(), req)
}

func (c *Client) WriteContext(ctx context.Context, req WriteRequest) (*WriteResponse, error) {
	if err := CheckAllowedRoots(req.Path, req.AllowedRoots); err != nil {
		return nil, err
	}
	if err := rejectTraversalPath("path", req.Path); err != nil {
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

func (c *Client) AbortUploadContext(ctx context.Context, uploadID string, allowedRoots []string) error {
	return c.AbortUploadWithOptionsContext(ctx, uploadID, "", TransferOptions{}, allowedRoots)
}

func (c *Client) AbortUploadWithOptionsContext(ctx context.Context, uploadID, remotePath string, opts TransferOptions, allowedRoots []string) error {
	if strings.TrimSpace(uploadID) == "" {
		return nil
	}
	abortCtx := carrier.WithRequestClass(ctx, carrier.RequestClassUpload)
	if opts.EffectivePinUploadEndpoint() {
		abortCtx = carrier.WithRouteAffinityKey(abortCtx, uploadID)
	}
	args := map[string]any{
		"action":    []byte("upload"),
		"upload_id": []byte(uploadID),
		"abort":     []byte("1"),
	}
	applyRemoteStagingArgs(args, remotePath, opts)
	_, err := c.execContext(abortCtx, args, allowedRoots)
	return err
}

func (c *Client) abortUploadBestEffortWithOptions(uploadID, remotePath string, opts TransferOptions, allowedRoots []string) {
	if strings.TrimSpace(uploadID) == "" {
		return
	}
	abortCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = c.AbortUploadWithOptionsContext(abortCtx, uploadID, remotePath, opts, allowedRoots)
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

func (c *Client) Delete(req DeleteRequest) (*DeleteResponse, error) {
	return c.DeleteContext(context.Background(), req)
}

func (c *Client) DeleteContext(ctx context.Context, req DeleteRequest) (*DeleteResponse, error) {
	if err := CheckAllowedRoots(req.Path, req.AllowedRoots); err != nil {
		return nil, err
	}
	if err := rejectTraversalPath("path", req.Path); err != nil {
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
	if err := rejectTraversalPath("path", req.Path); err != nil {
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
	if err := rejectTraversalPath("path", req.Path); err != nil {
		return nil, err
	}
	if err := rejectTraversalPath("new_path", req.NewPath); err != nil {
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
	if err := rejectTraversalPath("new_path", req.NewPath); err != nil {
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
