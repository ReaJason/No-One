package fsmanager

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"noone/internal/comm/session"
)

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
