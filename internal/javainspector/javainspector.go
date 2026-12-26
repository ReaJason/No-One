// Package javainspector defines the control-plane constants, request
// normalization, NTLV encoding, gzip JSON decoding, and bytecode packaging
// shared by the java.inspector split plugin family and java.memory_dump v1.1.0.
package javainspector

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"noone/internal/comm/ntlv"
)

const (
	PluginID               = "java.inspector"
	PluginVer              = "1.0.0"
	MemoryDumpPluginID     = "java.memory_dump"
	MemoryDumpPluginVer    = "1.1.0"
	InternalThreadsID      = "java.inspector.threads"
	InternalObjectsID      = "java.inspector.objects"
	InternalClassesID      = "java.inspector.classes"
	InternalClassloadersID = "java.inspector.classloaders"

	VariantProbe        = "java5-universal"
	VariantThreads      = "java5-threads"
	VariantObjects      = "java5-objects"
	VariantClasses      = "java5-classes"
	VariantClassloaders = "java5-classloaders"

	PanelRuntime      = "runtime"
	PanelThreads      = "threads"
	PanelObjects      = "objects"
	PanelClasses      = "classes"
	PanelHeap         = "heap"
	PanelClassloaders = "classloaders"

	DefaultReadTimeoutMS      uint32 = 15000
	DefaultHistogramTimeoutMS uint32 = 60000
	MinHeapDumpTimeoutMS      uint32 = 10000
	DefaultHeapDumpTimeoutMS  uint32 = 180000
	MaxHeapDumpTimeoutMS      uint32 = 600000

	MaxDecodedJSONBytes = 8 * 1024 * 1024
)

var AllInternalPluginIDs = []string{
	InternalThreadsID,
	InternalObjectsID,
	InternalClassesID,
	InternalClassloadersID,
}

func IsInternalPluginID(pluginID string) bool {
	trimmed := strings.TrimSpace(pluginID)
	return strings.HasPrefix(trimmed, PluginID+".")
}

func VariantForLayer(layerID string) string {
	switch strings.TrimSpace(layerID) {
	case PluginID:
		return VariantProbe
	case InternalThreadsID:
		return VariantThreads
	case InternalObjectsID:
		return VariantObjects
	case InternalClassesID:
		return VariantClasses
	case InternalClassloadersID:
		return VariantClassloaders
	default:
		return ""
	}
}

type Error struct {
	Code    string         `json:"error_code"`
	Message string         `json:"error_message"`
	Details map[string]any `json:"details,omitempty"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

// ==================== Request structs ====================

type ThreadsListRequest struct {
	NameContains  string `json:"name_contains,omitempty"`
	State         string `json:"state,omitempty"`
	Daemon        *bool  `json:"daemon,omitempty"`
	GroupContains string `json:"group_contains,omitempty"`
	Sort          string `json:"sort,omitempty"`
	Page          int    `json:"page,omitempty"`
	PageSize      int    `json:"page_size,omitempty"`
}

type ThreadsStackRequest struct {
	ThreadID     int64  `json:"thread_id,omitempty"`
	ThreadName   string `json:"thread_name,omitempty"`
	MaxFrames    int    `json:"max_frames,omitempty"`
	IncludeLocks *bool  `json:"include_locks,omitempty"`
}

type ThreadsDeadlockRequest struct {
	IncludeStacks *bool `json:"include_stacks,omitempty"`
	MaxFrames     int   `json:"max_frames,omitempty"`
}

type ThreadInterruptRequest struct {
	ThreadID int64  `json:"thread_id"`
	Reason   string `json:"reason,omitempty"`
}

type ObjectPathSegment struct {
	Type     string `json:"type"`
	Name     string `json:"name,omitempty"`
	Index    *int   `json:"index,omitempty"`
	KeyType  string `json:"key_type,omitempty"`
	Value    string `json:"value,omitempty"`
	Side     string `json:"side,omitempty"`
	Unstable bool   `json:"unstable,omitempty"`
}

type ObjectsSearchRequest struct {
	RootKind           string `json:"root_kind"`
	ContextPath        string `json:"context_path,omitempty"`
	ThreadID           int64  `json:"thread_id,omitempty"`
	ThreadName         string `json:"thread_name,omitempty"`
	LoaderID           string `json:"loader_id,omitempty"`
	ClassFilter        string `json:"class_filter,omitempty"`
	Match              string `json:"match,omitempty"`
	IncludeSubtypes    bool   `json:"include_subtypes,omitempty"`
	FieldFilter        string `json:"field_filter,omitempty"`
	ValueFilter        string `json:"value_filter,omitempty"`
	ValueMatch         string `json:"value_match,omitempty"`
	IncludeMetaObjects bool   `json:"include_meta_objects,omitempty"`
	MaxDepth           int    `json:"max_depth,omitempty"`
	MaxNodes           int    `json:"max_nodes,omitempty"`
	MaxResults         int    `json:"max_results,omitempty"`
	MaxArrayLength     int    `json:"max_array_length,omitempty"`
	MaxStringLength    int    `json:"max_string_length,omitempty"`
	TimeoutMS          int    `json:"timeout_ms,omitempty"`
}

type ObjectsInspectRequest struct {
	RootKind        string              `json:"root_kind"`
	ContextPath     string              `json:"context_path,omitempty"`
	ThreadID        int64               `json:"thread_id,omitempty"`
	ThreadName      string              `json:"thread_name,omitempty"`
	LoaderID        string              `json:"loader_id,omitempty"`
	Path            []ObjectPathSegment `json:"path,omitempty"`
	MaxFields       int                 `json:"max_fields,omitempty"`
	MaxArrayLength  int                 `json:"max_array_length,omitempty"`
	MaxStringLength int                 `json:"max_string_length,omitempty"`
}

type ClassesSearchRequest struct {
	Pattern  string `json:"pattern"`
	Match    string `json:"match,omitempty"`
	LoaderID string `json:"loader_id,omitempty"`
	Source   string `json:"source,omitempty"`
	Page     int    `json:"page,omitempty"`
	PageSize int    `json:"page_size,omitempty"`
}

type ClassesInfoRequest struct {
	ClassName  string `json:"class_name"`
	LoaderID   string `json:"loader_id,omitempty"`
	MaxMembers int    `json:"max_members,omitempty"`
}

type ClassesBytecodeRequest struct {
	ClassName      string `json:"class_name"`
	LoaderID       string `json:"loader_id,omitempty"`
	BytecodeSource string `json:"bytecode_source,omitempty"` // auto | memory | disk
	MaxBytes       int    `json:"max_bytes,omitempty"`
	Offset         int    `json:"offset,omitempty"`
	ChunkBytes     int    `json:"chunk_bytes,omitempty"`
}

type ClassesDecompileRequest struct {
	ClassName      string `json:"class_name"`
	LoaderID       string `json:"loader_id,omitempty"`
	BytecodeSource string `json:"bytecode_source,omitempty"` // auto | memory | disk
	MaxBytes       int    `json:"max_bytes,omitempty"`
}

type ClassesTamperCheckRequest struct {
	ClassName string `json:"class_name"`
	LoaderID  string `json:"loader_id,omitempty"`
	MaxBytes  int    `json:"max_bytes,omitempty"`
}

type ClassesStubMetadataRequest struct {
	ClassName  string   `json:"class_name,omitempty"`
	ClassNames []string `json:"class_names,omitempty"`
	LoaderID   string   `json:"loader_id,omitempty"`
	MaxDepth   int      `json:"max_depth,omitempty"`
	MaxClasses int      `json:"max_classes,omitempty"`
}

type BytecodeChunkResult struct {
	ClassName               string
	LoaderID                string
	LoaderClass             string
	ResourcePath            string
	CodeSource              string
	BytecodeSource          string
	EffectiveSource         string
	MemoryEngine            string
	MemoryUnavailableReason string
	Bytes                   []byte
	Size                    int
	TotalSize               int
	Offset                  int
	ChunkLength             int
	HasMore                 bool
	ClassfileMajor          int
	ClassfileMinor          int
	SHA256                  string
}

type ClassloadersTreeRequest struct {
	FocusLoaderID      string `json:"focus_loader_id,omitempty"`
	IncludeURLs        *bool  `json:"include_urls,omitempty"`
	IncludeThreadRefs  *bool  `json:"include_thread_refs,omitempty"`
	IncludeContextRefs *bool  `json:"include_context_refs,omitempty"`
	MaxDepth           int    `json:"max_depth,omitempty"`
	MaxNodes           int    `json:"max_nodes,omitempty"`
	MaxURLsPerLoader   int    `json:"max_urls_per_loader,omitempty"`
}

type HeapHistogramRequest struct {
	Top         int    `json:"top,omitempty"`
	AllObjects  *bool  `json:"all_objects,omitempty"`
	ClassFilter string `json:"class_filter,omitempty"`
}

type HeapDumpRequest struct {
	Path         string   `json:"path,omitempty"`
	Live         *bool    `json:"live,omitempty"`
	Overwrite    *bool    `json:"overwrite,omitempty"`
	TimeoutMS    uint32   `json:"timeout_ms,omitempty"`
	AllowedRoots []string `json:"-"`
}

// ==================== Helpers & encoders ====================

func clampInt(v, def, lo, hi int) int {
	if v == 0 {
		v = def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func boolDefaultTrue(p *bool) bool {
	if p == nil {
		return true
	}
	return *p
}

func boolFlag(b bool) []byte {
	if b {
		return []byte("1")
	}
	return []byte("0")
}

func EncodeThreadsListArgs(req ThreadsListRequest) (map[string]any, error) {
	sortBy := strings.ToLower(strings.TrimSpace(req.Sort))
	if sortBy == "" {
		sortBy = "id"
	}
	switch sortBy {
	case "id", "name", "cpu_time":
	default:
		return nil, &Error{Code: "invalid_input", Message: fmt.Sprintf("unsupported sort %q (want id, name, or cpu_time)", sortBy)}
	}
	page := clampInt(req.Page, 1, 1, 10000)
	pageSize := clampInt(req.PageSize, 100, 1, 500)
	args := map[string]any{
		"action":    []byte("list"),
		"sort":      []byte(sortBy),
		"page":      []byte(strconv.Itoa(page)),
		"page_size": []byte(strconv.Itoa(pageSize)),
	}
	if v := strings.TrimSpace(req.NameContains); v != "" {
		args["name_contains"] = []byte(v)
	}
	if v := strings.ToUpper(strings.TrimSpace(req.State)); v != "" {
		args["state"] = []byte(v)
	}
	if req.Daemon != nil {
		args["daemon"] = boolFlag(*req.Daemon)
	}
	if v := strings.TrimSpace(req.GroupContains); v != "" {
		args["group_contains"] = []byte(v)
	}
	return args, nil
}

func EncodeThreadsStackArgs(req ThreadsStackRequest) (map[string]any, error) {
	name := strings.TrimSpace(req.ThreadName)
	if req.ThreadID <= 0 && name == "" {
		return nil, &Error{Code: "invalid_input", Message: "thread_id or thread_name is required"}
	}
	maxFrames := clampInt(req.MaxFrames, 64, 1, 256)
	args := map[string]any{
		"action":        []byte("stack"),
		"max_frames":    []byte(strconv.Itoa(maxFrames)),
		"include_locks": boolFlag(boolDefaultTrue(req.IncludeLocks)),
	}
	if req.ThreadID > 0 {
		args["thread_id"] = []byte(strconv.FormatInt(req.ThreadID, 10))
	}
	if name != "" {
		args["thread_name"] = []byte(name)
	}
	return args, nil
}

func EncodeThreadsDeadlockArgs(req ThreadsDeadlockRequest) map[string]any {
	return map[string]any{
		"action":         []byte("deadlock"),
		"include_stacks": boolFlag(boolDefaultTrue(req.IncludeStacks)),
		"max_frames":     []byte(strconv.Itoa(clampInt(req.MaxFrames, 64, 1, 256))),
	}
}

func EncodeThreadInterruptArgs(req ThreadInterruptRequest) (map[string]any, error) {
	if req.ThreadID <= 0 {
		return nil, &Error{Code: "invalid_input", Message: "thread_id must be a positive integer"}
	}
	args := map[string]any{
		"action":    []byte("interrupt"),
		"thread_id": []byte(strconv.FormatInt(req.ThreadID, 10)),
	}
	if r := strings.TrimSpace(req.Reason); r != "" {
		args["reason"] = []byte(r)
	}
	return args, nil
}

func validateRootKind(rootKind string) (string, error) {
	rk := strings.ToLower(strings.TrimSpace(rootKind))
	switch rk {
	case "servlet_context", "spring_context", "thread", "thread_tccl", "classloader":
		return rk, nil
	default:
		return "", &Error{Code: "invalid_input", Message: fmt.Sprintf("unsupported root_kind %q (want servlet_context, spring_context, thread, thread_tccl, or classloader)", rootKind)}
	}
}

func EncodeObjectsSearchArgs(req ObjectsSearchRequest) (map[string]any, error) {
	rk, err := validateRootKind(req.RootKind)
	if err != nil {
		return nil, err
	}
	match := strings.ToLower(strings.TrimSpace(req.Match))
	if match == "" {
		match = "glob"
	}
	switch match {
	case "glob", "contains", "prefix", "exact":
	default:
		return nil, &Error{Code: "invalid_input", Message: fmt.Sprintf("unsupported match %q (want glob, contains, prefix, or exact)", match)}
	}
	valMatch := strings.ToLower(strings.TrimSpace(req.ValueMatch))
	if valMatch == "" {
		valMatch = "contains"
	}
	switch valMatch {
	case "equals", "contains", "prefix":
	default:
		return nil, &Error{Code: "invalid_input", Message: fmt.Sprintf("unsupported value_match %q (want equals, contains, or prefix)", valMatch)}
	}
	if (rk == "thread" || rk == "thread_tccl") && req.ThreadID <= 0 && strings.TrimSpace(req.ThreadName) == "" {
		return nil, &Error{Code: "invalid_input", Message: "thread_id or thread_name is required for root_kind=" + rk}
	}
	if rk == "classloader" && strings.TrimSpace(req.LoaderID) == "" {
		return nil, &Error{Code: "invalid_input", Message: "loader_id is required for root_kind=classloader"}
	}
	args := map[string]any{
		"action":               []byte("search"),
		"root_kind":            []byte(rk),
		"match":                []byte(match),
		"include_subtypes":     boolFlag(req.IncludeSubtypes),
		"value_match":          []byte(valMatch),
		"include_meta_objects": boolFlag(req.IncludeMetaObjects),
		"max_depth":            []byte(strconv.Itoa(clampInt(req.MaxDepth, 8, 1, 32))),
		"max_nodes":            []byte(strconv.Itoa(clampInt(req.MaxNodes, 20000, 1, 200000))),
		"max_results":          []byte(strconv.Itoa(clampInt(req.MaxResults, 100, 1, 500))),
		"max_array_length":     []byte(strconv.Itoa(clampInt(req.MaxArrayLength, 128, 1, 1024))),
		"max_string_length":    []byte(strconv.Itoa(clampInt(req.MaxStringLength, 512, 16, 4096))),
		"timeout_ms":           []byte(strconv.Itoa(clampInt(req.TimeoutMS, 3000, 200, 10000))),
	}
	if v := strings.TrimSpace(req.ContextPath); v != "" {
		args["context_path"] = []byte(v)
	}
	if req.ThreadID > 0 {
		args["thread_id"] = []byte(strconv.FormatInt(req.ThreadID, 10))
	}
	if v := strings.TrimSpace(req.ThreadName); v != "" {
		args["thread_name"] = []byte(v)
	}
	if v := strings.TrimSpace(req.LoaderID); v != "" {
		args["loader_id"] = []byte(v)
	}
	if v := strings.TrimSpace(req.ClassFilter); v != "" {
		args["class_filter"] = []byte(v)
	}
	if v := strings.TrimSpace(req.FieldFilter); v != "" {
		args["field_filter"] = []byte(v)
	}
	if req.ValueFilter != "" {
		args["value_filter"] = []byte(req.ValueFilter)
	}
	return args, nil
}

func EncodeObjectsInspectArgs(req ObjectsInspectRequest) (map[string]any, error) {
	rk, err := validateRootKind(req.RootKind)
	if err != nil {
		return nil, err
	}
	if (rk == "thread" || rk == "thread_tccl") && req.ThreadID <= 0 && strings.TrimSpace(req.ThreadName) == "" {
		return nil, &Error{Code: "invalid_input", Message: "thread_id or thread_name is required for root_kind=" + rk}
	}
	if rk == "classloader" && strings.TrimSpace(req.LoaderID) == "" {
		return nil, &Error{Code: "invalid_input", Message: "loader_id is required for root_kind=classloader"}
	}
	if len(req.Path) > 64 {
		return nil, &Error{Code: "invalid_input", Message: "object path exceeds maximum depth of 64 segments"}
	}
	args := map[string]any{
		"action":            []byte("inspect"),
		"root_kind":         []byte(rk),
		"path_count":        []byte(strconv.Itoa(len(req.Path))),
		"max_fields":        []byte(strconv.Itoa(clampInt(req.MaxFields, 100, 1, 500))),
		"max_array_length":  []byte(strconv.Itoa(clampInt(req.MaxArrayLength, 32, 1, 256))),
		"max_string_length": []byte(strconv.Itoa(clampInt(req.MaxStringLength, 512, 16, 4096))),
	}
	if v := strings.TrimSpace(req.ContextPath); v != "" {
		args["context_path"] = []byte(v)
	}
	if req.ThreadID > 0 {
		args["thread_id"] = []byte(strconv.FormatInt(req.ThreadID, 10))
	}
	if v := strings.TrimSpace(req.ThreadName); v != "" {
		args["thread_name"] = []byte(v)
	}
	if v := strings.TrimSpace(req.LoaderID); v != "" {
		args["loader_id"] = []byte(v)
	}
	for i, seg := range req.Path {
		pfx := fmt.Sprintf("path_%d_", i)
		segType := strings.ToLower(strings.TrimSpace(seg.Type))
		switch segType {
		case "field":
			if seg.Name == "" {
				return nil, &Error{Code: "invalid_input", Message: fmt.Sprintf("path[%d].name is required for field segment", i)}
			}
			args[pfx+"type"] = []byte("field")
			args[pfx+"name"] = []byte(seg.Name)
		case "array_index", "collection_index":
			if seg.Index == nil || *seg.Index < 0 {
				return nil, &Error{Code: "invalid_input", Message: fmt.Sprintf("path[%d].index must be >= 0 for %s segment", i, segType)}
			}
			args[pfx+"type"] = []byte(segType)
			args[pfx+"index"] = []byte(strconv.Itoa(*seg.Index))
		case "map_key":
			kt := strings.ToLower(strings.TrimSpace(seg.KeyType))
			switch kt {
			case "string", "number", "boolean", "enum":
			default:
				return nil, &Error{Code: "invalid_input", Message: fmt.Sprintf("path[%d].key_type %q must be string, number, boolean, or enum", i, seg.KeyType)}
			}
			args[pfx+"type"] = []byte("map_key")
			args[pfx+"key_type"] = []byte(kt)
			args[pfx+"value"] = []byte(seg.Value)
		case "map_entry":
			if seg.Index == nil || *seg.Index < 0 {
				return nil, &Error{Code: "invalid_input", Message: fmt.Sprintf("path[%d].index must be >= 0 for map_entry segment", i)}
			}
			side := strings.ToLower(strings.TrimSpace(seg.Side))
			if side == "" {
				side = "value"
			}
			if side != "key" && side != "value" {
				return nil, &Error{Code: "invalid_input", Message: fmt.Sprintf("path[%d].side must be key or value", i)}
			}
			args[pfx+"type"] = []byte("map_entry")
			args[pfx+"index"] = []byte(strconv.Itoa(*seg.Index))
			args[pfx+"side"] = []byte(side)
		default:
			return nil, &Error{Code: "invalid_input", Message: fmt.Sprintf("unsupported path[%d].type %q", i, seg.Type)}
		}
	}
	return args, nil
}

func EncodeClassesSearchArgs(req ClassesSearchRequest) (map[string]any, error) {
	pattern := strings.TrimSpace(req.Pattern)
	if pattern == "" {
		return nil, &Error{Code: "invalid_input", Message: "pattern is required"}
	}
	match := strings.ToLower(strings.TrimSpace(req.Match))
	if match == "" {
		match = "contains"
	}
	switch match {
	case "exact", "prefix", "glob", "contains":
	default:
		return nil, &Error{Code: "invalid_input", Message: fmt.Sprintf("unsupported match %q", match)}
	}
	src := strings.ToLower(strings.TrimSpace(req.Source))
	if src == "" {
		src = "all"
	}
	switch src {
	case "all", "loaded", "observed", "classpath":
	default:
		return nil, &Error{Code: "invalid_input", Message: fmt.Sprintf("unsupported source %q (want all, loaded, observed, or classpath)", src)}
	}
	args := map[string]any{
		"action":    []byte("search"),
		"pattern":   []byte(pattern),
		"match":     []byte(match),
		"source":    []byte(src),
		"page":      []byte(strconv.Itoa(clampInt(req.Page, 1, 1, 10000))),
		"page_size": []byte(strconv.Itoa(clampInt(req.PageSize, 50, 1, 200))),
	}
	if lid := strings.TrimSpace(req.LoaderID); lid != "" {
		args["loader_id"] = []byte(lid)
	}
	return args, nil
}

func EncodeClassesInfoArgs(req ClassesInfoRequest) (map[string]any, error) {
	cn := strings.TrimSpace(req.ClassName)
	if cn == "" {
		return nil, &Error{Code: "invalid_input", Message: "class_name is required"}
	}
	args := map[string]any{
		"action":      []byte("info"),
		"class_name":  []byte(cn),
		"max_members": []byte(strconv.Itoa(clampInt(req.MaxMembers, 200, 1, 500))),
	}
	if lid := strings.TrimSpace(req.LoaderID); lid != "" {
		args["loader_id"] = []byte(lid)
	}
	return args, nil
}

func NormalizeBytecodeSource(raw string) (string, error) {
	src := strings.ToLower(strings.TrimSpace(raw))
	if src == "" {
		return "auto", nil
	}
	switch src {
	case "auto", "memory", "disk":
		return src, nil
	default:
		return "", &Error{Code: "invalid_input", Message: fmt.Sprintf("unsupported bytecode_source %q (want auto, memory, or disk)", raw)}
	}
}

func EncodeClassesBytecodeArgs(req ClassesBytecodeRequest) (map[string]any, error) {
	cn := strings.TrimSpace(req.ClassName)
	if cn == "" {
		return nil, &Error{Code: "invalid_input", Message: "class_name is required"}
	}
	if req.Offset < 0 {
		return nil, &Error{Code: "invalid_input", Message: "offset must be >= 0"}
	}
	src, err := NormalizeBytecodeSource(req.BytecodeSource)
	if err != nil {
		return nil, err
	}
	args := map[string]any{
		"action":          []byte("bytecode"),
		"class_name":      []byte(cn),
		"bytecode_source": []byte(src),
	}
	if req.ChunkBytes > 0 || req.Offset > 0 {
		chunkBytes := clampInt(req.ChunkBytes, 196608, 1, 196608)
		maxTotal := clampInt(req.MaxBytes, 2*1024*1024, 1, 16*1024*1024)
		args["offset"] = []byte(strconv.Itoa(req.Offset))
		args["chunk_bytes"] = []byte(strconv.Itoa(chunkBytes))
		args["max_bytes"] = []byte(strconv.Itoa(maxTotal))
	} else {
		args["max_bytes"] = []byte(strconv.Itoa(clampInt(req.MaxBytes, 65536, 1, 262144)))
	}
	if lid := strings.TrimSpace(req.LoaderID); lid != "" {
		args["loader_id"] = []byte(lid)
	}
	return args, nil
}

func EncodeClassesTamperCheckArgs(req ClassesTamperCheckRequest) (map[string]any, error) {
	cn := strings.TrimSpace(req.ClassName)
	if cn == "" {
		return nil, &Error{Code: "invalid_input", Message: "class_name is required"}
	}
	args := map[string]any{
		"action":     []byte("tamper_check"),
		"class_name": []byte(cn),
	}
	if lid := strings.TrimSpace(req.LoaderID); lid != "" {
		args["loader_id"] = []byte(lid)
	}
	return args, nil
}

func EncodeClassesStubMetadataArgs(req ClassesStubMetadataRequest) (map[string]any, error) {
	cn := strings.TrimSpace(req.ClassName)
	cleaned := make([]string, 0, len(req.ClassNames))
	seen := make(map[string]struct{}, len(req.ClassNames))
	for _, item := range req.ClassNames {
		t := strings.TrimSpace(item)
		if t == "" {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		cleaned = append(cleaned, t)
	}
	if cn == "" && len(cleaned) == 0 {
		return nil, &Error{Code: "invalid_input", Message: "class_name or class_names is required"}
	}
	maxDepth := req.MaxDepth
	if maxDepth < 0 {
		maxDepth = 0
	} else if maxDepth > 2 {
		maxDepth = 2
	}
	if req.MaxDepth == 0 {
		maxDepth = 2
	}
	maxClasses := clampInt(req.MaxClasses, 128, 1, 128)
	args := map[string]any{
		"action":      []byte("stub_metadata"),
		"max_depth":   []byte(strconv.Itoa(maxDepth)),
		"max_classes": []byte(strconv.Itoa(maxClasses)),
	}
	if cn != "" {
		args["class_name"] = []byte(cn)
	}
	if len(cleaned) > 0 {
		args["class_names"] = []byte(strings.Join(cleaned, "\n"))
	}
	if lid := strings.TrimSpace(req.LoaderID); lid != "" {
		args["loader_id"] = []byte(lid)
	}
	return args, nil
}

func EncodeClassloadersTreeArgs(req ClassloadersTreeRequest) map[string]any {
	args := map[string]any{
		"action":               []byte("tree"),
		"include_urls":         boolFlag(boolDefaultTrue(req.IncludeURLs)),
		"include_thread_refs":  boolFlag(boolDefaultTrue(req.IncludeThreadRefs)),
		"include_context_refs": boolFlag(boolDefaultTrue(req.IncludeContextRefs)),
		"max_depth":            []byte(strconv.Itoa(clampInt(req.MaxDepth, 16, 1, 32))),
		"max_nodes":            []byte(strconv.Itoa(clampInt(req.MaxNodes, 500, 1, 2000))),
		"max_urls_per_loader":  []byte(strconv.Itoa(clampInt(req.MaxURLsPerLoader, 50, 1, 200))),
	}
	if v := strings.TrimSpace(req.FocusLoaderID); v != "" {
		args["focus_loader_id"] = []byte(v)
	}
	return args
}

func NormalizeHeapDumpTimeoutMS(raw uint32) (uint32, error) {
	if raw == 0 {
		return DefaultHeapDumpTimeoutMS, nil
	}
	if raw < MinHeapDumpTimeoutMS || raw > MaxHeapDumpTimeoutMS {
		return 0, &Error{
			Code:    "invalid_input",
			Message: fmt.Sprintf("timeout_ms must be between %d and %d (got %d)", MinHeapDumpTimeoutMS, MaxHeapDumpTimeoutMS, raw),
		}
	}
	return raw, nil
}

// ==================== Response decoders ====================

// DecompressGzipJSON decompresses a bounded gzip-compressed JSON payload (up to MaxDecodedJSONBytes).
func DecompressGzipJSON(raw []byte) ([]byte, error) {
	zr, zerr := gzip.NewReader(bytes.NewReader(raw))
	if zerr != nil {
		return nil, &Error{Code: "decode_error", Message: "invalid gzip payload: " + zerr.Error()}
	}
	defer func() { _ = zr.Close() }()
	unpacked, rerr := io.ReadAll(io.LimitReader(zr, MaxDecodedJSONBytes+1))
	if rerr != nil {
		return nil, &Error{Code: "decode_error", Message: "decompress payload: " + rerr.Error()}
	}
	if len(unpacked) > MaxDecodedJSONBytes {
		return nil, &Error{Code: "response_too_large", Message: "decompressed inspector payload exceeds 8 MiB limit"}
	}
	return unpacked, nil
}

// DecodeJSONPayload checks ok=="0" errors and decodes z="g" gzip-compressed JSON from NTLV Data.
func DecodeJSONPayload(data map[string]any) (decoded map[string]any, truncated bool, truncatedReason string, err error) {
	if data == nil {
		return nil, false, "", &Error{Code: "empty_response", Message: "target plugin returned empty data"}
	}
	if okStr := strings.TrimSpace(ntlv.ScalarString(data["ok"])); okStr == "0" {
		code := strings.TrimSpace(ntlv.ScalarString(data["error_code"]))
		if code == "" {
			code = "plugin_error"
		}
		msg := strings.TrimSpace(ntlv.ScalarString(data["error_message"]))
		if msg == "" {
			msg = code
		}
		return nil, false, "", &Error{Code: code, Message: msg}
	}
	truncated = strings.TrimSpace(ntlv.ScalarString(data["truncated"])) == "1"
	truncatedReason = strings.TrimSpace(ntlv.ScalarString(data["truncated_reason"]))

	rawVal, hasD := data["d"]
	if !hasD || rawVal == nil {
		// Fallback for flat scalar responses
		flat := make(map[string]any, len(data))
		for k, v := range data {
			flat[k] = ntlv.ScalarString(v)
		}
		return flat, truncated, truncatedReason, nil
	}
	rawBytes, ok := rawVal.([]byte)
	if !ok {
		rawBytes = []byte(ntlv.ScalarString(rawVal))
	}
	zMode := strings.TrimSpace(ntlv.ScalarString(data["z"]))
	jsonBytes := rawBytes
	if zMode == "g" {
		unpacked, derr := DecompressGzipJSON(rawBytes)
		if derr != nil {
			return nil, false, "", derr
		}
		jsonBytes = unpacked
	}
	if err := json.Unmarshal(jsonBytes, &decoded); err != nil {
		return nil, false, "", &Error{Code: "decode_error", Message: "invalid inspector JSON: " + err.Error()}
	}
	if t, ok := decoded["truncated"].(bool); ok && t {
		truncated = true
		if tr, ok := decoded["truncated_reason"].(string); ok && tr != "" {
			truncatedReason = tr
		}
	}
	return decoded, truncated, truncatedReason, nil
}

// DecodeBytecodeChunk decodes raw bytecode bytes and optional chunking metadata from NTLV data.
func DecodeBytecodeChunk(data map[string]any) (*BytecodeChunkResult, error) {
	if data == nil {
		return nil, &Error{Code: "empty_response", Message: "target plugin returned empty bytecode response"}
	}
	if strings.TrimSpace(ntlv.ScalarString(data["ok"])) == "0" {
		code := strings.TrimSpace(ntlv.ScalarString(data["error_code"]))
		if code == "" {
			code = "bytecode_unavailable"
		}
		msg := strings.TrimSpace(ntlv.ScalarString(data["error_message"]))
		if msg == "" {
			msg = code
		}
		details := map[string]any{}
		for _, k := range []string{"class_name", "loader_id", "resource_path", "code_source", "sha256", "bytecode_source", "effective_source", "memory_engine", "memory_unavailable_reason"} {
			if v := strings.TrimSpace(ntlv.ScalarString(data[k])); v != "" {
				details[k] = v
			}
		}
		for _, k := range []string{"size", "max_bytes", "classfile_major", "classfile_minor"} {
			if raw := strings.TrimSpace(ntlv.ScalarString(data[k])); raw != "" {
				if parsed, perr := strconv.Atoi(raw); perr == nil {
					details[k] = parsed
				}
			}
		}
		if extraSize := strings.TrimSpace(ntlv.ScalarString(data["size"])); extraSize != "" {
			msg = fmt.Sprintf("%s (size=%s, sha256=%s, code_source=%s)",
				msg,
				extraSize,
				strings.TrimSpace(ntlv.ScalarString(data["sha256"])),
				strings.TrimSpace(ntlv.ScalarString(data["code_source"])),
			)
		}
		if len(details) == 0 {
			details = nil
		}
		return nil, &Error{Code: code, Message: msg, Details: details}
	}
	rawVal, ok := data["bytes"]
	if !ok || rawVal == nil {
		return nil, &Error{Code: "bytecode_unavailable", Message: "target did not return bytecode bytes"}
	}
	rawBytes, ok := rawVal.([]byte)
	if !ok {
		return nil, &Error{Code: "decode_error", Message: "bytecode field is not raw bytes"}
	}
	size, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["size"])))
	if size <= 0 {
		size = len(rawBytes)
	}
	totalSize, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["total_size"])))
	if totalSize <= 0 {
		totalSize = size
	}
	offset, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["offset"])))
	chunkLen, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["chunk_length"])))
	if chunkLen <= 0 {
		chunkLen = len(rawBytes)
	}
	hasMoreRaw := strings.TrimSpace(ntlv.ScalarString(data["has_more"]))
	hasMore := hasMoreRaw == "1" || strings.EqualFold(hasMoreRaw, "true")
	major, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["classfile_major"])))
	minor, _ := strconv.Atoi(strings.TrimSpace(ntlv.ScalarString(data["classfile_minor"])))
	return &BytecodeChunkResult{
		ClassName:               strings.TrimSpace(ntlv.ScalarString(data["class_name"])),
		LoaderID:                strings.TrimSpace(ntlv.ScalarString(data["loader_id"])),
		LoaderClass:             strings.TrimSpace(ntlv.ScalarString(data["loader_class"])),
		ResourcePath:            strings.TrimSpace(ntlv.ScalarString(data["resource_path"])),
		CodeSource:              strings.TrimSpace(ntlv.ScalarString(data["code_source"])),
		BytecodeSource:          strings.TrimSpace(ntlv.ScalarString(data["bytecode_source"])),
		EffectiveSource:         strings.TrimSpace(ntlv.ScalarString(data["effective_source"])),
		MemoryEngine:            strings.TrimSpace(ntlv.ScalarString(data["memory_engine"])),
		MemoryUnavailableReason: strings.TrimSpace(ntlv.ScalarString(data["memory_unavailable_reason"])),
		Bytes:                   rawBytes,
		Size:                    size,
		TotalSize:               totalSize,
		Offset:                  offset,
		ChunkLength:             chunkLen,
		HasMore:                 hasMore,
		ClassfileMajor:          major,
		ClassfileMinor:          minor,
		SHA256:                  strings.TrimSpace(ntlv.ScalarString(data["sha256"])),
	}, nil
}

// DecodeBytecodeResponse packages raw byte[] from Java 5 NTLV directly into Base64 on the control plane.
func DecodeBytecodeResponse(data map[string]any) (map[string]any, error) {
	chunk, err := DecodeBytecodeChunk(data)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"class_name":      chunk.ClassName,
		"loader_id":       chunk.LoaderID,
		"loader_class":    chunk.LoaderClass,
		"resource_path":   chunk.ResourcePath,
		"code_source":     chunk.CodeSource,
		"encoding":        "base64",
		"bytes_base64":    base64.StdEncoding.EncodeToString(chunk.Bytes),
		"size":            chunk.Size,
		"total_size":      chunk.TotalSize,
		"offset":          chunk.Offset,
		"chunk_length":    chunk.ChunkLength,
		"has_more":        chunk.HasMore,
		"classfile_major": chunk.ClassfileMajor,
		"classfile_minor": chunk.ClassfileMinor,
		"sha256":          chunk.SHA256,
	}
	if chunk.BytecodeSource != "" {
		out["bytecode_source"] = chunk.BytecodeSource
	}
	if chunk.EffectiveSource != "" {
		out["effective_source"] = chunk.EffectiveSource
	}
	if chunk.MemoryEngine != "" {
		out["memory_engine"] = chunk.MemoryEngine
	}
	if chunk.MemoryUnavailableReason != "" {
		out["memory_unavailable_reason"] = chunk.MemoryUnavailableReason
	}
	return out, nil
}
