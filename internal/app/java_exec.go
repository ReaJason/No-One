package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/javainspector"
	"noone/internal/store"
)

const (
	javaExecArtifactTTL         = 1 * time.Hour
	maxJavaExecArtifactsPerSite = 16
)

type javaExecCachedArtifact struct {
	ID               string
	SiteID           string
	CreatedAt        time.Time
	ExpiresAt        time.Time
	PrimaryClassName string
	TargetRelease    int
	Classes          []javagen.SnippetCompiledClass
}

// JavaExecEnvelope is the unified response envelope across all Java Code Execution panels.
type JavaExecEnvelope struct {
	EntryID       string              `json:"entry_id,omitempty"`
	Panel         string              `json:"panel"`
	Action        string              `json:"action"`
	Source        string              `json:"source,omitempty"`
	PluginID      string              `json:"plugin_id"`
	LayerID       string              `json:"layer_id,omitempty"`
	PluginVer     string              `json:"plugin_ver"`
	RunID         string              `json:"run_id,omitempty"`
	HostID        string              `json:"host_id,omitempty"`
	Status        string              `json:"status"` // ok | error
	TargetSummary string              `json:"target_summary,omitempty"`
	CacheHit      bool                `json:"cache_hit"`
	DurationMS    int64               `json:"duration_ms"`
	Truncated     bool                `json:"truncated"`
	ErrorCode     string              `json:"error_code,omitempty"`
	ErrorMessage  string              `json:"error_message,omitempty"`
	Data          any                 `json:"data,omitempty"`
	Logs          []PluginRunLogEntry `json:"logs,omitempty"`
}

// JavaExecProbeData merges live target JVM probe facts with local ECJ compiler status.
type JavaExecProbeData struct {
	HostID                   string                     `json:"host_id,omitempty"`
	JavaVersion              string                     `json:"java_version,omitempty"`
	JavaVMVersion            string                     `json:"java_vm_version,omitempty"`
	JavaVendor               string                     `json:"java_vendor,omitempty"`
	JavaVMName               string                     `json:"java_vm_name,omitempty"`
	ClassVersion             string                     `json:"class_version,omitempty"`
	ClassMajor               int                        `json:"class_major,omitempty"`
	RecommendedTargetRelease int                        `json:"recommended_target_release"`
	PID                      string                     `json:"pid,omitempty"`
	OSName                   string                     `json:"os_name,omitempty"`
	OSArch                   string                     `json:"os_arch,omitempty"`
	Bits                     string                     `json:"bits,omitempty"`
	Endian                   string                     `json:"endian,omitempty"`
	TmpDir                   string                     `json:"tmp_dir,omitempty"`
	WorkDir                  string                     `json:"work_dir,omitempty"`
	StagingDir               string                     `json:"staging_dir,omitempty"`
	StagingWritable          bool                       `json:"staging_writable"`
	StagingNoExec            string                     `json:"staging_noexec,omitempty"`
	JNAStatus                string                     `json:"jna_status,omitempty"`
	FFMSupported             bool                       `json:"ffm_supported"`
	FFMAvailable             bool                       `json:"ffm_available"`
	FFMStatus                string                     `json:"ffm_status,omitempty"`
	ActiveJARs               int                        `json:"active_jars"`
	ActiveUploads            int                        `json:"active_uploads"`
	ActiveJNAHandles         int                        `json:"active_jna_handles"`
	ActiveToolLeases         int                        `json:"active_tool_leases"`
	HelperAvailable          bool                       `json:"helper_available"`
	HelperStaged             bool                       `json:"helper_staged"`
	HungExecThreads          int                        `json:"hung_exec_threads"`
	BytecodeLoaded           bool                       `json:"bytecode_loaded"`
	RunnerLoaded             bool                       `json:"runner_loaded"`
	JakartaServlet           bool                       `json:"jakarta_servlet"`
	JavaxServlet             bool                       `json:"javax_servlet"`
	Compiler                 javagen.CompilerMatrixInfo `json:"compiler"`
}

type JavaBytecodeRunInput struct {
	ClassBytesB64     string               `json:"class_bytes_b64,omitempty"`
	ClassBytesHex     string               `json:"class_bytes_hex,omitempty"`
	ArtifactID        string               `json:"artifact_id,omitempty"`
	ArtifactClassName string               `json:"artifact_class_name,omitempty"`
	ClassName         string               `json:"class_name,omitempty"`
	Method            string               `json:"method,omitempty"`
	Args              string               `json:"args,omitempty"`
	Parent            *javaexec.ParentSpec `json:"parent,omitempty"`
	TimeoutMS         uint32               `json:"timeout_ms,omitempty"`
}

type JavaBytecodeRunData struct {
	ClassName        string `json:"class_name,omitempty"`
	Method           string `json:"method,omitempty"`
	MethodSignature  string `json:"method_signature,omitempty"`
	Static           bool   `json:"static"`
	ParentKind       string `json:"parent_kind,omitempty"`
	ClassMajor       int    `json:"class_major,omitempty"`
	TargetClassMajor int    `json:"target_class_major,omitempty"`
	ClassBytesLen    int    `json:"class_bytes_len"`
	ChunkedUpload    bool   `json:"chunked_upload"`
	UploadID         string `json:"upload_id,omitempty"`
	Result           string `json:"result,omitempty"`
	ResultEncoding   string `json:"result_encoding,omitempty"`
	ResultType       string `json:"result_type,omitempty"`
	ResultTotalBytes int    `json:"result_total_bytes,omitempty"`
	Stdout           string `json:"stdout,omitempty"`
	Stderr           string `json:"stderr,omitempty"`
	StdoutTruncated  bool   `json:"stdout_truncated,omitempty"`
	StderrTruncated  bool   `json:"stderr_truncated,omitempty"`
	Truncated        bool   `json:"truncated"`
	ExceptionClass   string `json:"exception_class,omitempty"`
	ExceptionMessage string `json:"exception_message,omitempty"`
	StackTrace       string `json:"stack_trace,omitempty"`
	StackTruncated   bool   `json:"stack_truncated"`
	AvailableMethods string `json:"available_methods,omitempty"`
	Expected         string `json:"expected,omitempty"`
	Actual           string `json:"actual,omitempty"`
	SourceArtifactID string `json:"source_artifact_id,omitempty"`
}

type JavaSnippetDiagnosticInfo struct {
	Kind     string `json:"kind"`
	Line     int    `json:"line"`
	UserLine int    `json:"user_line,omitempty"`
	Column   int    `json:"column"`
	Code     string `json:"code,omitempty"`
	Message  string `json:"message"`
}

type JavaSnippetClassMeta struct {
	ClassName             string `json:"class_name"`
	SimpleName            string `json:"simple_name"`
	MajorVersion          int    `json:"major_version"`
	SizeBytes             int    `json:"size_bytes"`
	SHA256                string `json:"sha256"`
	IsPublic              bool   `json:"is_public"`
	IsInterfaceOrAbstract bool   `json:"is_interface_or_abstract"`
	HasNoArgConstructor   bool   `json:"has_no_arg_constructor"`
	OverridesToString     bool   `json:"overrides_to_string"`
	ClassBytesB64         string `json:"class_bytes_b64,omitempty"`
}

type JavaSnippetCompileInput struct {
	Template        string               `json:"template,omitempty"` // auto | body | class
	Mode            string               `json:"mode,omitempty"`     // alias of template
	Source          string               `json:"source,omitempty"`
	SourceName      string               `json:"source_name,omitempty"`
	ClassName       string               `json:"class_name,omitempty"`
	Imports         []string             `json:"imports,omitempty"`
	Body            string               `json:"body,omitempty"`
	TargetRelease   int                  `json:"target_release,omitempty"`
	ClasspathJarB64 string               `json:"classpath_jar_b64,omitempty"`
	Parent          *javaexec.ParentSpec `json:"parent,omitempty"`
	ParentJarID     string               `json:"parent_jar_id,omitempty"`
	ParentJarIDs    []string             `json:"parent_jar_ids,omitempty"`
	AutoStub        *bool                `json:"auto_stub,omitempty"`
}

type JavaSnippetCompileData struct {
	Template             string                      `json:"template"`
	CompilerEngine       string                      `json:"compiler_engine"`
	TargetRelease        int                         `json:"target_release"`
	ArtifactID           string                      `json:"artifact_id,omitempty"`
	PrimaryClass         string                      `json:"primary_class,omitempty"`
	ClassCount           int                         `json:"class_count"`
	TotalBytes           int                         `json:"total_bytes"`
	BodyStartLine        int                         `json:"body_start_line,omitempty"`
	BodyLineCount        int                         `json:"body_line_count,omitempty"`
	GeneratedSource      string                      `json:"generated_source,omitempty"`
	Diagnostics          []JavaSnippetDiagnosticInfo `json:"diagnostics"`
	Classes              []JavaSnippetClassMeta      `json:"classes"`
	CompileMS            int64                       `json:"compile_ms"`
	UnresolvedTypes      []string                    `json:"unresolved_types,omitempty"`
	GeneratedStubClasses []string                    `json:"generated_stub_classes,omitempty"`
	StubFetchMS          int64                       `json:"stub_fetch_ms,omitempty"`
}

type JavaSnippetRunInput struct {
	Template                string               `json:"template,omitempty"` // auto | body | class
	Mode                    string               `json:"mode,omitempty"`     // alias of template
	Source                  string               `json:"source,omitempty"`
	SourceName              string               `json:"source_name,omitempty"`
	ClassName               string               `json:"class_name,omitempty"`
	Imports                 []string             `json:"imports,omitempty"`
	Body                    string               `json:"body,omitempty"`
	Method                  string               `json:"method,omitempty"`
	Args                    []string             `json:"args,omitempty"`
	Params                  map[string]string    `json:"params,omitempty"`
	Parent                  *javaexec.ParentSpec `json:"parent,omitempty"`
	TargetRelease           int                  `json:"target_release,omitempty"`
	AllowDefaultToString    bool                 `json:"allow_default_to_string,omitempty"`
	DisallowDefaultToString bool                 `json:"-"`
	ClasspathJarB64         string               `json:"classpath_jar_b64,omitempty"`
	ObjectHandle            string               `json:"object_handle,omitempty"`
	AutoStub                *bool                `json:"auto_stub,omitempty"`
	TimeoutMS               uint32               `json:"timeout_ms,omitempty"`
	skipActivityAudit       bool
	historySource           string
	scriptPluginID          string
	scriptPluginName        string
}

func (in *JavaSnippetRunInput) UnmarshalJSON(data []byte) error {
	type alias JavaSnippetRunInput
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var probe struct {
		AllowDefaultToString *bool `json:"allow_default_to_string"`
	}
	if err := json.Unmarshal(data, &probe); err == nil && probe.AllowDefaultToString != nil && !*probe.AllowDefaultToString {
		decoded.DisallowDefaultToString = true
	}
	*in = JavaSnippetRunInput(decoded)
	return nil
}

type JavaSnippetRunData struct {
	Compile            JavaSnippetCompileData `json:"compile"`
	ClassName          string                 `json:"class_name,omitempty"`
	Method             string                 `json:"method,omitempty"`
	MethodSignature    string                 `json:"method_signature,omitempty"`
	ParentKind         string                 `json:"parent_kind,omitempty"`
	ObjectHandleStatus string                 `json:"object_handle_status,omitempty"`
	ClassMajor         int                    `json:"class_major,omitempty"`
	TargetClassMajor   int                    `json:"target_class_major,omitempty"`
	TimedOut           bool                   `json:"timed_out"`
	Result             string                 `json:"result,omitempty"`
	BufferedOutput     string                 `json:"buffered_output,omitempty"`
	Stdout             string                 `json:"stdout,omitempty"`
	Stderr             string                 `json:"stderr,omitempty"`
	StdoutTruncated    bool                   `json:"stdout_truncated,omitempty"`
	StderrTruncated    bool                   `json:"stderr_truncated,omitempty"`
	ResultType         string                 `json:"result_type,omitempty"`
	ResultTotalBytes   int                    `json:"result_total_bytes,omitempty"`
	Truncated          bool                   `json:"truncated"`
	ExceptionClass     string                 `json:"exception_class,omitempty"`
	ExceptionMessage   string                 `json:"exception_message,omitempty"`
	StackTrace         string                 `json:"stack_trace,omitempty"`
	StackTruncated     bool                   `json:"stack_truncated"`
	ExecMS             int64                  `json:"exec_ms"`
}

// ==================== Artifact cache ====================

func (s *Service) cleanupSiteJavaExecArtifacts(siteID string) {
	if siteID == "" {
		return
	}
	s.javaExecMu.Lock()
	delete(s.javaExecArtifacts, siteID)
	s.javaExecMu.Unlock()
}

func (s *Service) cacheJavaExecArtifact(siteID, primaryClass string, targetRelease int, classes []javagen.SnippetCompiledClass) string {
	now := time.Now()
	artID := newID("jeart")
	copied := make([]javagen.SnippetCompiledClass, len(classes))
	copy(copied, classes)

	s.javaExecMu.Lock()
	defer s.javaExecMu.Unlock()

	if s.javaExecArtifacts == nil {
		s.javaExecArtifacts = make(map[string]map[string]*javaExecCachedArtifact)
	}
	bucket := s.javaExecArtifacts[siteID]
	if bucket == nil {
		bucket = make(map[string]*javaExecCachedArtifact)
		s.javaExecArtifacts[siteID] = bucket
	}
	for id, entry := range bucket {
		if now.After(entry.ExpiresAt) {
			delete(bucket, id)
		}
	}
	for len(bucket) >= maxJavaExecArtifactsPerSite {
		var oldestID string
		var oldestTime time.Time
		for id, entry := range bucket {
			if oldestID == "" || entry.CreatedAt.Before(oldestTime) {
				oldestID = id
				oldestTime = entry.CreatedAt
			}
		}
		if oldestID == "" {
			break
		}
		delete(bucket, oldestID)
	}
	bucket[artID] = &javaExecCachedArtifact{
		ID:               artID,
		SiteID:           siteID,
		CreatedAt:        now,
		ExpiresAt:        now.Add(javaExecArtifactTTL),
		PrimaryClassName: primaryClass,
		TargetRelease:    targetRelease,
		Classes:          copied,
	}
	return artID
}

func (s *Service) lookupJavaExecArtifact(siteID, artifactID string) (*javaExecCachedArtifact, bool) {
	now := time.Now()
	s.javaExecMu.Lock()
	defer s.javaExecMu.Unlock()

	bucket := s.javaExecArtifacts[siteID]
	if bucket == nil {
		return nil, false
	}
	entry, ok := bucket[artifactID]
	if !ok || entry == nil {
		return nil, false
	}
	if now.After(entry.ExpiresAt) {
		delete(bucket, artifactID)
		return nil, false
	}
	return entry, true
}

func (s *Service) requireJavaSite(ctx context.Context, siteID string) (*store.Site, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(site.Runtime, "java") {
		return nil, &javaexec.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("java_exec is only available for java sites (got %q)", site.Runtime),
		}
	}
	return site, nil
}

func (s *Service) GetJavaExecArtifact(ctx context.Context, siteID, artifactID, className string) (filename, contentType string, data []byte, err error) {
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		return "", "", nil, err
	}
	artID := strings.TrimSpace(artifactID)
	if artID == "" {
		return "", "", nil, &javaexec.Error{Code: "invalid_input", Message: "artifact_id is required"}
	}
	art, ok := s.lookupJavaExecArtifact(siteID, artID)
	if !ok {
		return "", "", nil, &javaexec.Error{Code: "not_found", Message: "compiled artifact not found or expired"}
	}

	wantClass := strings.TrimSpace(className)
	if wantClass != "" || len(art.Classes) == 1 {
		var chosen *javagen.SnippetCompiledClass
		if wantClass != "" {
			for i := range art.Classes {
				if art.Classes[i].ClassName == wantClass || art.Classes[i].SimpleName == wantClass {
					chosen = &art.Classes[i]
					break
				}
			}
			if chosen == nil {
				return "", "", nil, &javaexec.Error{Code: "not_found", Message: fmt.Sprintf("class %q not found in artifact %s", wantClass, artID)}
			}
		} else {
			chosen = &art.Classes[0]
		}
		raw, decErr := base64.StdEncoding.DecodeString(chosen.ClassBytesB64)
		if decErr != nil {
			return "", "", nil, fmt.Errorf("decode cached class %s: %w", chosen.ClassName, decErr)
		}
		safeName := chosen.SimpleName
		if safeName == "" {
			safeName = "Snippet"
		}
		return safeName + ".class", "application/java-vm", raw, nil
	}

	// Multi-class artifact -> package as in-memory JAR
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	manifest := "Manifest-Version: 1.0\r\nCreated-By: 17.0 (Eclipse Compiler)\r\n"
	if art.PrimaryClassName != "" {
		manifest += "Main-Class: " + art.PrimaryClassName + "\r\n"
	}
	mw, merr := zw.Create("META-INF/MANIFEST.MF")
	if merr != nil {
		return "", "", nil, merr
	}
	if _, merr = mw.Write([]byte(manifest)); merr != nil {
		return "", "", nil, merr
	}
	for _, cls := range art.Classes {
		raw, decErr := base64.StdEncoding.DecodeString(cls.ClassBytesB64)
		if decErr != nil {
			return "", "", nil, fmt.Errorf("decode cached class %s: %w", cls.ClassName, decErr)
		}
		entryPath := strings.ReplaceAll(cls.ClassName, ".", "/") + ".class"
		cw, cerr := zw.Create(entryPath)
		if cerr != nil {
			return "", "", nil, cerr
		}
		if _, cerr = cw.Write(raw); cerr != nil {
			return "", "", nil, cerr
		}
	}
	if cerr := zw.Close(); cerr != nil {
		return "", "", nil, cerr
	}
	baseName := art.PrimaryClassName
	if idx := strings.LastIndexByte(baseName, '.'); idx >= 0 {
		baseName = baseName[idx+1:]
	}
	if baseName == "" {
		baseName = "snippet"
	}
	return baseName + ".jar", "application/java-archive", buf.Bytes(), nil
}

// ==================== Chunked bytecode helpers ====================

func (s *Service) uploadChunkedBytecode(
	ctx context.Context,
	pc session.EndpointSession,
	pluginVer string,
	payload []byte,
	entry string,
	forceInline bool,
	classBytes []byte,
	timeoutMS uint32,
) (string, error) {
	sha := javaexec.SHA256Hex(classBytes)
	beginResp, err := pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:    assets.PluginIDBytecodeLoader,
		PluginVer:   pluginVer,
		Payload:     payload,
		ForceInline: forceInline,
		Entry:       entry,
		Args: map[string]any{
			"action":      []byte("assemble_begin"),
			"total_bytes": []byte(strconv.Itoa(len(classBytes))),
			"sha256":      []byte(sha),
		},
		TimeoutMS: timeoutMS,
	})
	if err != nil {
		return "", err
	}
	beginMap := ntlvStringMap(beginResp.Data)
	if !beginResp.OK || beginMap["ok"] == "0" {
		return "", &javaexec.Error{
			Code:    firstNonEmpty(beginResp.ErrorCode, beginMap["error_code"], "internal_error"),
			Message: firstNonEmpty(beginResp.ErrorMessage, beginMap["error_message"], "assemble_begin failed"),
		}
	}
	uploadID := strings.TrimSpace(beginMap["upload_id"])
	if uploadID == "" {
		return "", &javaexec.Error{Code: "internal_error", Message: "assemble_begin did not return upload_id"}
	}
	for off := 0; off < len(classBytes); off += javaexec.BytecodeChunkBytes {
		end := min(off+javaexec.BytecodeChunkBytes, len(classBytes))
		chunkResp, cerr := pc.InvokePlugin(ctx, session.PluginExecRequest{
			PluginID:    assets.PluginIDBytecodeLoader,
			PluginVer:   pluginVer,
			Payload:     payload,
			ForceInline: forceInline,
			Entry:       entry,
			Args: map[string]any{
				"action":    []byte("assemble_append"),
				"upload_id": []byte(uploadID),
				"chunk":     classBytes[off:end],
			},
			TimeoutMS: timeoutMS,
		})
		if cerr != nil {
			s.abortChunkedBytecode(ctx, pc, pluginVer, payload, entry, forceInline, uploadID)
			return "", cerr
		}
		chunkMap := ntlvStringMap(chunkResp.Data)
		if !chunkResp.OK || chunkMap["ok"] == "0" {
			s.abortChunkedBytecode(ctx, pc, pluginVer, payload, entry, forceInline, uploadID)
			return "", &javaexec.Error{
				Code:    firstNonEmpty(chunkResp.ErrorCode, chunkMap["error_code"], "internal_error"),
				Message: firstNonEmpty(chunkResp.ErrorMessage, chunkMap["error_message"], "assemble_append failed"),
			}
		}
	}
	return uploadID, nil
}

func (s *Service) abortChunkedBytecode(
	ctx context.Context,
	pc session.EndpointSession,
	pluginVer string,
	payload []byte,
	entry string,
	forceInline bool,
	uploadID string,
) {
	if uploadID == "" {
		return
	}
	_, _ = pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:    assets.PluginIDBytecodeLoader,
		PluginVer:   pluginVer,
		Payload:     payload,
		ForceInline: forceInline,
		Entry:       entry,
		Args: map[string]any{
			"action":    []byte("assemble_abort"),
			"upload_id": []byte(uploadID),
		},
		TimeoutMS: 5000,
	})
}

func (s *Service) uploadChunkedBytecodeHostLayer(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	pluginVer string,
	classBytes []byte,
	timeoutMS uint32,
) (string, error) {
	sha := javaexec.SHA256Hex(classBytes)
	beginResp, err := s.invokeJavaExecHostLayer(ctx, site, keys, pc, assets.PluginIDBytecodeLoader, pluginVer, map[string]any{
		"action":      []byte("assemble_begin"),
		"total_bytes": []byte(strconv.Itoa(len(classBytes))),
		"sha256":      []byte(sha),
	}, timeoutMS)
	if err != nil {
		return "", err
	}
	beginMap := ntlvStringMap(beginResp.Data)
	if !beginResp.OK || beginMap["ok"] == "0" {
		return "", &javaexec.Error{
			Code:    firstNonEmpty(beginResp.ErrorCode, beginMap["error_code"], "internal_error"),
			Message: firstNonEmpty(beginResp.ErrorMessage, beginMap["error_message"], "assemble_begin failed"),
		}
	}
	uploadID := strings.TrimSpace(beginMap["upload_id"])
	if uploadID == "" {
		return "", &javaexec.Error{Code: "internal_error", Message: "assemble_begin did not return upload_id"}
	}
	for off := 0; off < len(classBytes); off += javaexec.BytecodeChunkBytes {
		end := min(off+javaexec.BytecodeChunkBytes, len(classBytes))
		chunkResp, cerr := s.invokeJavaExecHostLayer(ctx, site, keys, pc, assets.PluginIDBytecodeLoader, pluginVer, map[string]any{
			"action":    []byte("assemble_append"),
			"upload_id": []byte(uploadID),
			"chunk":     classBytes[off:end],
		}, timeoutMS)
		if cerr != nil {
			s.abortChunkedBytecodeHostLayer(ctx, site, keys, pc, pluginVer, uploadID)
			return "", cerr
		}
		chunkMap := ntlvStringMap(chunkResp.Data)
		if !chunkResp.OK || chunkMap["ok"] == "0" {
			s.abortChunkedBytecodeHostLayer(ctx, site, keys, pc, pluginVer, uploadID)
			return "", &javaexec.Error{
				Code:    firstNonEmpty(chunkResp.ErrorCode, chunkMap["error_code"], "internal_error"),
				Message: firstNonEmpty(chunkResp.ErrorMessage, chunkMap["error_message"], "assemble_append failed"),
			}
		}
	}
	return uploadID, nil
}

func (s *Service) abortChunkedBytecodeHostLayer(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	pluginVer string,
	uploadID string,
) {
	if uploadID == "" {
		return
	}
	_, _ = s.invokeJavaExecHostLayer(ctx, site, keys, pc, assets.PluginIDBytecodeLoader, pluginVer, map[string]any{
		"action":    []byte("assemble_abort"),
		"upload_id": []byte(uploadID),
	}, 5000)
}

// ==================== History helpers ====================

func (s *Service) persistJavaExecHistory(siteID string, env *JavaExecEnvelope, reqObj any) {
	if siteID == "" || env == nil {
		return
	}
	var reqRaw json.RawMessage
	if reqObj != nil {
		if b, err := json.Marshal(reqObj); err == nil {
			reqRaw = b
		}
	}
	id := newID("jex")
	env.EntryID = id
	respRaw, err := json.Marshal(env)
	if err != nil {
		env.EntryID = ""
		log.Printf("persistJavaExecHistory: marshal response for site %s: %v", siteID, err)
		return
	}
	entry := store.JavaExecHistoryEntry{
		ID:            id,
		SiteID:        siteID,
		CreatedAt:     nowRFC3339(),
		Panel:         env.Panel,
		Action:        env.Action,
		Source:        env.Source,
		PluginID:      env.PluginID,
		LayerID:       env.LayerID,
		PluginVer:     env.PluginVer,
		RunID:         env.RunID,
		HostID:        env.HostID,
		Status:        env.Status,
		TargetSummary: env.TargetSummary,
		CacheHit:      env.CacheHit,
		DurationMS:    env.DurationMS,
		Truncated:     env.Truncated,
		ErrorCode:     env.ErrorCode,
		ErrorMessage:  env.ErrorMessage,
		Request:       reqRaw,
		Response:      respRaw,
	}
	saved, err := s.store.AppendJavaExecHistory(context.Background(), entry, store.DefaultJavaExecHistoryLimit)
	if err != nil {
		env.EntryID = ""
		log.Printf("persistJavaExecHistory: append history for site %s: %v", siteID, err)
		return
	}
	if saved != nil && saved.ID != "" {
		env.EntryID = saved.ID
	}
}

func (s *Service) recordMirroredBytecodeExecHistory(siteID string, actor Actor, pluginVer, runID string, args map[string]string, out *ExecSitePluginResponse, opErr error) {
	if siteID == "" {
		return
	}
	source := "plugins"
	if actor.Type == "mcp" {
		source = "run_target_toolkit"
	}
	className := strings.TrimSpace(args["class_name"])
	method := strings.TrimSpace(args["method"])
	if out != nil {
		if m := strings.TrimSpace(out.Result["method"]); m != "" {
			method = m
		}
	}
	if method == "" {
		method = "auto"
	}
	summary := method
	if className != "" {
		summary = className + "#" + method
	}
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelBytecode,
		Action:        "exec",
		Source:        source,
		PluginID:      assets.PluginIDBytecodeLoader,
		PluginVer:     pluginVer,
		RunID:         runID,
		Status:        "ok",
		TargetSummary: summary,
	}
	if out != nil {
		env.CacheHit = out.CacheHit
		env.DurationMS = out.DurationMS
		env.Logs = out.Logs
		env.Truncated = out.Result["truncated"] == "1" || out.Result["stack_truncated"] == "1"
		data := map[string]any{}
		for k, v := range out.Result {
			data[k] = v
		}
		env.Data = data
		if cn := strings.TrimSpace(out.Result["class_name"]); cn != "" && className == "" {
			env.TargetSummary = cn + "#" + method
		}
		if out.Result["ok"] == "0" {
			env.Status = "error"
			env.ErrorCode = firstNonEmpty(out.Result["error_code"], "invocation_failed")
			env.ErrorMessage = out.Result["error_message"]
		}
	} else if opErr != nil {
		env.Status = "error"
		env.ErrorCode = errorCodeOf(opErr)
		env.ErrorMessage = opErr.Error()
	}
	reqSummary := map[string]any{
		"class_name": className,
		"method":     method,
		"args":       args["args"],
		"parent":     args["parent_kind"],
	}
	if args["class_bytes_b64"] != "" {
		reqSummary["class_bytes_b64_len"] = len(args["class_bytes_b64"])
	}
	if args["class_bytes_hex"] != "" {
		reqSummary["class_bytes_hex_len"] = len(args["class_bytes_hex"])
	}
	s.persistJavaExecHistory(siteID, env, reqSummary)
}

func (s *Service) ListJavaExecHistory(ctx context.Context, siteID string, q store.JavaExecHistoryQuery) ([]store.JavaExecHistoryEntry, error) {
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.ListJavaExecHistory(ctx, siteID, q)
}

// ==================== Probe ====================

func (s *Service) ProbeJavaCodeExec(ctx context.Context, actor Actor, siteID, stagingPath string) (*JavaExecEnvelope, error) {
	trace := newPluginRunTrace()
	source := "java_exec"
	if actor.Type == "mcp" {
		source = "inspect_java_code_exec"
	}
	actName := "java.code_exec.probe"
	if actor.Type == "mcp" {
		actName = "mcp.inspect_java_code_exec"
	}
	staging := strings.TrimSpace(stagingPath)
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecRead, nil)
	params := map[string]any{"action": "probe"}
	if staging != "" {
		params["staging_path"] = staging
	}
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, staging, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java code execution probe rejected",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	s.pruneSitePendingJarUploads(siteID, time.Now())
	trace.add("prepare", "info", "Preparing Java code execution runtime probe", params)

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.pingTimeout, 12*time.Second))
	if err != nil {
		trace.add("error", "error", "Failed to initialize site session", map[string]any{"error_code": errorCodeOf(err), "error_message": err.Error()})
		s.logActivityWithDetails(ctx, actor, actName, siteID, staging, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java code execution probe denied or failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	trace.add("artifact", "info", "Prepared internal Java code execution host", map[string]any{
		"plugin_id":  assets.PluginIDJavaCodeExecHost,
		"plugin_ver": "1.0.0",
		"layer_id":   assets.PluginIDJavaCodeExecHost,
	})

	execArgs := map[string]any{"action": []byte("probe")}
	if staging != "" {
		execArgs["staging_path"] = []byte(staging)
	}
	allowedRoots := allowedRootsFromScope(authScope)
	applyAllowedRootsArg(execArgs, allowedRoots)

	trace.add("dispatch", "info", "Probing target JVM runtime and staging directory", nil)
	started := time.Now()
	resp, err := s.invokeJavaExecHost(reqCtx, site, keys, pc, execArgs, 10000)
	durMS := time.Since(started).Milliseconds()
	if err != nil {
		trace.add("error", "error", "Target probe RPC failed", map[string]any{"error_code": errorCodeOf(err), "error_message": err.Error()})
		s.logActivityWithDetails(ctx, actor, actName, site.ID, staging, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java code execution probe failed",
			Params:    params,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	m := ntlvStringMap(resp.Data)
	if !resp.OK || m["ok"] == "0" {
		errCode := firstNonEmpty(resp.ErrorCode, m["error_code"], "probe_failed")
		errMsg := firstNonEmpty(resp.ErrorMessage, m["error_message"])
		if errCode == "path_not_allowed" {
			pErr := &javaexec.Error{
				Code:    "path_not_allowed",
				Message: firstNonEmpty(errMsg, "path outside allowed_roots"),
			}
			s.logActivityWithDetails(ctx, actor, actName, site.ID, staging, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary:    "Java code execution probe staging_dir denied outside allowed_roots",
				TargetPath: staging,
				Params:     params,
				AuthScope:  authScope,
				Result:     errorResultDetails(pErr),
			})
			return nil, pErr
		}
		trace.add("response", "error", "Target probe returned error", map[string]any{"error_code": errCode, "error_message": errMsg})
		env := &JavaExecEnvelope{
			Panel:        "probe",
			Action:       "probe",
			Source:       source,
			PluginID:     javaexec.HostPluginID,
			LayerID:      assets.PluginIDJavaCodeExecHost,
			PluginVer:    "1.0.0",
			RunID:        trace.runID,
			Status:       "error",
			CacheHit:     resp.CacheHit,
			DurationMS:   max(resp.DurationMS, durMS),
			ErrorCode:    errCode,
			ErrorMessage: errMsg,
			Logs:         trace.logs(),
		}
		s.persistJavaExecHistory(site.ID, env, params)
		s.logActivityWithDetails(ctx, actor, actName, site.ID, staging, "allow", errCode, &store.ActivityDetails{
			Summary:   "Java code execution probe returned error",
			Params:    params,
			AuthScope: authScope,
			Result:    map[string]any{"error_code": errCode, "error_message": errMsg},
		})
		return env, nil
	}
	if len(allowedRoots) > 0 {
		remoteStaging := strings.TrimSpace(m["staging_dir"])
		if cerr := javaexec.CheckAllowedRoots(remoteStaging, allowedRoots); cerr != nil {
			deniedTarget := firstNonEmpty(remoteStaging, staging)
			s.logActivityWithDetails(ctx, actor, actName, site.ID, deniedTarget, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary:    "Java code execution probe staging_dir denied outside allowed_roots",
				TargetPath: deniedTarget,
				Params:     params,
				AuthScope:  authScope,
				Result:     errorResultDetails(cerr),
			})
			return nil, cerr
		}
	}
	classMajor, _ := strconv.Atoi(m["class_major"])
	activeJARs, _ := strconv.Atoi(m["active_jars"])
	activeUploads, _ := strconv.Atoi(m["active_uploads"])
	activeJNAHandles, _ := strconv.Atoi(m["active_jna_handles"])
	activeToolLeases, _ := strconv.Atoi(m["active_tool_leases"])
	hungExecThreads, _ := strconv.Atoi(m["hung_exec_threads"])
	helperStaged := m["helper_staged"] == "1"
	bytecodeLoaded := false
	runnerLoaded := true
	if listResp, lerr := pc.PluginList(reqCtx); lerr == nil && listResp != nil {
		runnerLoaded = false
		hostLoaded := false
		for _, p := range listResp.Plugins {
			if p.PluginID == assets.PluginIDBytecodeLoader {
				bytecodeLoaded = true
			}
			if p.PluginID == assets.PluginIDJavaCodeExecSnippetRunner {
				runnerLoaded = true
			}
			if p.PluginID == assets.PluginIDJavaCodeExecHost {
				hostLoaded = true
			}
		}
		if hostLoaded {
			kh := hex.EncodeToString(keys.Magic[:])
			s.mu.Lock()
			if cur := s.pluginClients[site.ID]; cur != nil && cur.keyHash == kh && cur.ep == site.Endpoint {
				if _, ok := cur.stagedHostLayers[assets.PluginIDBytecodeLoader]; ok {
					bytecodeLoaded = true
				}
				if _, ok := cur.stagedHostLayers[assets.PluginIDJavaCodeExecSnippetRunner]; ok {
					runnerLoaded = true
				}
			}
			s.mu.Unlock()
		}
	}

	s.rememberSiteProbedJakarta(site.ID, m)
	_, _, _, helperErr := assets.ResolveNativeHelperBinary(m["os_name"], m["os_arch"], "")
	probeData := JavaExecProbeData{
		HostID:                   m["host_id"],
		JavaVersion:              m["java_version"],
		JavaVMVersion:            m["java_vm_version"],
		JavaVendor:               m["java_vendor"],
		JavaVMName:               m["java_vm_name"],
		ClassVersion:             m["class_version"],
		ClassMajor:               classMajor,
		RecommendedTargetRelease: javaexec.RecommendedTargetRelease(classMajor),
		PID:                      m["pid"],
		OSName:                   m["os_name"],
		OSArch:                   m["os_arch"],
		Bits:                     m["bits"],
		Endian:                   m["endian"],
		TmpDir:                   m["tmp_dir"],
		WorkDir:                  m["work_dir"],
		StagingDir:               m["staging_dir"],
		StagingWritable:          m["staging_writable"] == "1",
		StagingNoExec:            m["staging_noexec"],
		JNAStatus:                m["jna_status"],
		FFMSupported:             m["ffm_supported"] == "1",
		FFMAvailable:             m["ffm_available"] == "1",
		FFMStatus:                m["ffm_status"],
		ActiveJARs:               activeJARs,
		ActiveUploads:            activeUploads,
		ActiveJNAHandles:         activeJNAHandles,
		ActiveToolLeases:         activeToolLeases,
		HelperAvailable:          helperErr == nil || helperStaged,
		HelperStaged:             helperStaged,
		HungExecThreads:          hungExecThreads,
		BytecodeLoaded:           bytecodeLoaded,
		RunnerLoaded:             runnerLoaded,
		JakartaServlet:           m["jakarta_servlet"] == "1",
		JavaxServlet:             m["javax_servlet"] == "1",
		Compiler:                 javagen.DefaultRunner().CompilerMatrix(),
	}

	trace.add("response", "success", "Received runtime probe snapshot", map[string]any{
		"java_version":               probeData.JavaVersion,
		"class_major":                probeData.ClassMajor,
		"recommended_target_release": probeData.RecommendedTargetRelease,
		"compiler_engine":            probeData.Compiler.Engine,
		"staging_noexec":             probeData.StagingNoExec,
	})
	trace.add("complete", "success", "Probe completed", map[string]any{"duration_ms": max(resp.DurationMS, durMS)})

	summary := strings.TrimSpace("Java " + probeData.JavaVersion + " (" + probeData.OSName + "/" + probeData.OSArch + ")")
	env := &JavaExecEnvelope{
		Panel:         "probe",
		Action:        "probe",
		Source:        source,
		PluginID:      javaexec.HostPluginID,
		LayerID:       assets.PluginIDJavaCodeExecHost,
		PluginVer:     "1.0.0",
		RunID:         trace.runID,
		HostID:        probeData.HostID,
		Status:        "ok",
		TargetSummary: summary,
		CacheHit:      resp.CacheHit,
		DurationMS:    max(resp.DurationMS, durMS),
		Data:          probeData,
		Logs:          trace.logs(),
	}
	s.persistJavaExecHistory(site.ID, env, params)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, staging, "allow", "ok", &store.ActivityDetails{
		Summary:   "Probed Java code execution runtime: " + summary,
		Params:    params,
		AuthScope: authScope,
		Result: map[string]any{
			"java_version":               probeData.JavaVersion,
			"class_major":                probeData.ClassMajor,
			"recommended_target_release": probeData.RecommendedTargetRelease,
			"staging_noexec":             probeData.StagingNoExec,
			"compiler_available":         probeData.Compiler.Available,
		},
	})
	return env, nil
}

// ==================== Bytecode Loader v1.1.0 ====================

func (s *Service) RunJavaBytecode(ctx context.Context, actor Actor, siteID string, in JavaBytecodeRunInput) (*JavaExecEnvelope, error) {
	source := "java_exec"
	actName := "java.code_exec.bytecode"
	if actor.Type == "mcp" {
		source = "run_java_bytecode"
		actName = "mcp.run_java_bytecode"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, strings.TrimSpace(in.ClassName), "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java bytecode execution rejected",
			Params:    map[string]any{"class_name": in.ClassName, "method": in.Method},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	trace := newPluginRunTrace()

	parent, err := javaexec.NormalizeParentSpec(in.Parent)
	if err != nil {
		return nil, err
	}
	method := strings.TrimSpace(in.Method)
	if method == "" {
		method = "auto"
	}
	className := strings.TrimSpace(in.ClassName)

	var classBytes []byte
	var inputFormat string
	sourceArtifactID := strings.TrimSpace(in.ArtifactID)
	if sourceArtifactID != "" {
		art, ok := s.lookupJavaExecArtifact(siteID, sourceArtifactID)
		if !ok {
			return nil, &javaexec.Error{Code: "not_found", Message: "compiled artifact not found or expired: " + sourceArtifactID}
		}
		want := strings.TrimSpace(in.ArtifactClassName)
		if want == "" && className != "" {
			want = className
		}
		var chosen *javagen.SnippetCompiledClass
		if want != "" {
			for i := range art.Classes {
				if art.Classes[i].ClassName == want || art.Classes[i].SimpleName == want {
					chosen = &art.Classes[i]
					break
				}
			}
			if chosen == nil {
				return nil, &javaexec.Error{Code: "not_found", Message: fmt.Sprintf("class %q not found in artifact %s", want, sourceArtifactID)}
			}
		} else if len(art.Classes) > 0 {
			for i := range art.Classes {
				if art.Classes[i].ClassName == art.PrimaryClassName {
					chosen = &art.Classes[i]
					break
				}
			}
			if chosen == nil {
				chosen = &art.Classes[0]
			}
		}
		if chosen == nil {
			return nil, &javaexec.Error{Code: "invalid_class_bytes", Message: "artifact contains no compiled classes"}
		}
		classBytes, err = base64.StdEncoding.DecodeString(chosen.ClassBytesB64)
		if err != nil {
			return nil, &javaexec.Error{Code: "invalid_class_bytes", Message: "corrupt artifact class bytes"}
		}
		if className == "" {
			className = chosen.ClassName
		}
		inputFormat = "artifact"
	} else {
		classBytes, inputFormat, err = javaexec.DecodeClassBytes(in.ClassBytesB64, in.ClassBytesHex, javaexec.MaxBytecodeTotalBytes)
		if err != nil {
			return nil, err
		}
	}

	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = javaexec.DefaultBytecodeTimeoutMS
	}
	if timeoutMS < 100 {
		timeoutMS = 100
	}
	if timeoutMS > javaexec.MaxExecTimeoutMS {
		timeoutMS = javaexec.MaxExecTimeoutMS
	}

	reqSummary := map[string]any{
		"class_name":         className,
		"method":             method,
		"args":               in.Args,
		"parent":             parent,
		"class_bytes_len":    len(classBytes),
		"input_format":       inputFormat,
		"timeout_ms":         timeoutMS,
		"source_artifact_id": sourceArtifactID,
	}
	trace.add("prepare", "info", "Validated bytecode execution request", reqSummary)

	callTimeout := max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+8*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, callTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, className, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java bytecode execution denied or failed",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	payload, entry, pluginVer, variantID, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, assets.PluginIDBytecodeLoader)
	if err != nil {
		return nil, err
	}
	trace.add("artifact", "info", "Prepared java.bytecode plugin payload", map[string]any{
		"plugin_id":     assets.PluginIDBytecodeLoader,
		"plugin_ver":    pluginVer,
		"variant":       variantID,
		"payload_bytes": len(payload),
	})

	allowedRoots := allowedRootsFromScope(authScope)
	execArgs := map[string]any{
		"method":      []byte(method),
		"parent_kind": []byte(parent.Kind),
		"timeout_ms":  []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
	}
	applyAllowedRootsArg(execArgs, allowedRoots)
	useHost := parent.RequiresHost()
	switch parent.Kind {
	case "jar", "jars":
		jarIDs := parent.EffectiveJarIDs()
		execArgs["parent_jar_id"] = []byte(strings.Join(jarIDs, ","))
		expectedSHAs := make([]string, len(jarIDs))
		hasExpectedSHA := false
		for i, jid := range jarIDs {
			if cerr := s.checkCachedDiskJarAllowedRoots(site.ID, jid, allowedRoots); cerr != nil {
				s.logActivityWithDetails(ctx, actor, actName, site.ID, jid, "deny", "path_not_allowed", &store.ActivityDetails{
					Summary:    "Java bytecode parent JAR outside allowed_roots",
					TargetPath: jid,
					Params:     reqSummary,
					AuthScope:  authScope,
					Result:     errorResultDetails(cerr),
					HighRisk:   true,
				})
				return nil, cerr
			}
			expectedSHA := s.lookupLoadedJarSHA(site.ID, jid)
			if expectedSHA == "" || (len(allowedRoots) > 0 && !s.isKnownAllowedJarHandle(site.ID, jid, allowedRoots)) {
				hostSHA, herr := s.lookupParentJarSHAFromHost(reqCtx, site, keys, pc, jid, allowedRoots)
				if herr != nil {
					errCode := errorCodeOf(herr)
					if errCode == "path_not_allowed" {
						s.logActivityWithDetails(ctx, actor, actName, site.ID, jid, "deny", "path_not_allowed", &store.ActivityDetails{
							Summary:    "Java bytecode parent JAR outside allowed_roots",
							TargetPath: jid,
							Params:     reqSummary,
							AuthScope:  authScope,
							Result:     errorResultDetails(herr),
							HighRisk:   true,
						})
						return nil, herr
					}
					if len(allowedRoots) > 0 {
						s.logActivityWithDetails(ctx, actor, actName, site.ID, jid, "allow", errCode, &store.ActivityDetails{
							Summary:    "Java bytecode parent JAR validation failed",
							TargetPath: jid,
							Params:     reqSummary,
							AuthScope:  authScope,
							Result:     errorResultDetails(herr),
							HighRisk:   true,
						})
						return nil, herr
					}
				} else if hostSHA != "" {
					expectedSHA = hostSHA
				}
			}
			if expectedSHA != "" {
				expectedSHAs[i] = expectedSHA
				hasExpectedSHA = true
			}
		}
		if hasExpectedSHA {
			execArgs["expected_parent_jar_sha256"] = []byte(strings.Join(expectedSHAs, ","))
		}
	case "loader":
		execArgs["parent_loader_id"] = []byte(parent.LoaderID)
	}
	if className != "" {
		execArgs["class_name"] = []byte(className)
	}
	if in.Args != "" {
		execArgs["args"] = []byte(in.Args)
	}

	var chunked bool
	var uploadID string
	layerID := ""
	if useHost {
		layerID = assets.PluginIDBytecodeLoader
	}
	if len(classBytes) > javaexec.MaxBytecodeInlineBytes {
		chunked = true
		if useHost {
			uploadID, err = s.uploadChunkedBytecodeHostLayer(reqCtx, site, keys, pc, pluginVer, classBytes, timeoutMS)
		} else {
			uploadID, err = s.uploadChunkedBytecode(reqCtx, pc, pluginVer, payload, entry, false, classBytes, timeoutMS)
		}
		if err != nil {
			trace.add("error", "error", "Chunked bytecode upload failed", map[string]any{"error_code": errorCodeOf(err), "error_message": err.Error()})
			env := &JavaExecEnvelope{
				Panel:         javaexec.PanelBytecode,
				Action:        "exec",
				Source:        source,
				PluginID:      assets.PluginIDBytecodeLoader,
				LayerID:       layerID,
				PluginVer:     pluginVer,
				RunID:         trace.runID,
				Status:        "error",
				TargetSummary: formatBytecodeTarget(className, method),
				ErrorCode:     errorCodeOf(err),
				ErrorMessage:  err.Error(),
				Logs:          trace.logs(),
			}
			s.persistJavaExecHistory(site.ID, env, reqSummary)
			s.logActivityWithDetails(ctx, actor, actName, site.ID, className, "allow", env.ErrorCode, &store.ActivityDetails{
				Summary:   "Java bytecode chunked upload failed",
				Params:    reqSummary,
				AuthScope: authScope,
				Result:    errorResultDetails(err),
				HighRisk:  true,
			})
			return env, nil
		}
		execArgs["upload_id"] = []byte(uploadID)
		trace.add("artifact", "info", "Uploaded large bytecode in chunks", map[string]any{
			"upload_id":   uploadID,
			"total_bytes": len(classBytes),
			"chunk_bytes": javaexec.BytecodeChunkBytes,
		})
	} else {
		execArgs["class_bytes"] = classBytes
	}

	trace.add("dispatch", "info", "Invoking java.bytecode in memory", map[string]any{
		"class_name": className,
		"method":     method,
		"parent":     parent.Kind,
		"chunked":    chunked,
	})
	started := time.Now()
	rpcTimeoutMS := timeoutMS + 4000
	var resp *session.PluginExecResponse
	if useHost {
		resp, err = s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, assets.PluginIDBytecodeLoader, pluginVer, execArgs, rpcTimeoutMS)
	} else {
		resp, err = pc.InvokePlugin(reqCtx, session.PluginExecRequest{
			PluginID:  assets.PluginIDBytecodeLoader,
			PluginVer: pluginVer,
			Payload:   payload,
			Entry:     entry,
			Args:      execArgs,
			TimeoutMS: rpcTimeoutMS,
		})
	}
	durMS := time.Since(started).Milliseconds()
	if err != nil {
		if uploadID != "" {
			if useHost {
				s.abortChunkedBytecodeHostLayer(reqCtx, site, keys, pc, pluginVer, uploadID)
			} else {
				s.abortChunkedBytecode(reqCtx, pc, pluginVer, payload, entry, false, uploadID)
			}
		}
		trace.add("error", "error", "Target RPC failed", map[string]any{"error_code": errorCodeOf(err), "error_message": err.Error()})
		s.logActivityWithDetails(ctx, actor, actName, site.ID, className, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java bytecode execution failed",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}

	m := ntlvStringMap(resp.Data)
	classMajor, _ := strconv.Atoi(m["class_major"])
	targetMajor, _ := strconv.Atoi(m["target_class_major"])
	resultTotalBytes, _ := strconv.Atoi(m["result_total_bytes"])
	resolvedClass := m["class_name"]
	if resolvedClass == "" {
		resolvedClass = className
	}
	data := JavaBytecodeRunData{
		ClassName:        resolvedClass,
		Method:           firstNonEmpty(m["method"], method),
		MethodSignature:  m["method_signature"],
		Static:           m["static"] == "1",
		ParentKind:       firstNonEmpty(m["parent_kind"], parent.Kind),
		ClassMajor:       classMajor,
		TargetClassMajor: targetMajor,
		ClassBytesLen:    len(classBytes),
		ChunkedUpload:    chunked,
		UploadID:         uploadID,
		Result:           m["result"],
		ResultEncoding:   m["result_encoding"],
		ResultType:       m["result_type"],
		ResultTotalBytes: resultTotalBytes,
		Stdout:           m["stdout"],
		Stderr:           m["stderr"],
		StdoutTruncated:  m["stdout_truncated"] == "1",
		StderrTruncated:  m["stderr_truncated"] == "1",
		Truncated:        m["truncated"] == "1",
		ExceptionClass:   m["exception_class"],
		ExceptionMessage: m["exception_message"],
		StackTrace:       m["stack_trace"],
		StackTruncated:   m["stack_truncated"] == "1",
		AvailableMethods: m["available_methods"],
		Expected:         m["expected"],
		Actual:           m["actual"],
		SourceArtifactID: sourceArtifactID,
	}

	status := "ok"
	var errCode, errMsg string
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "invocation_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
		if errCode == "path_not_allowed" {
			pErr := &javaexec.Error{Code: "path_not_allowed", Message: firstNonEmpty(errMsg, "path outside allowed_roots")}
			s.logActivityWithDetails(ctx, actor, actName, site.ID, data.ClassName, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary:    "Java bytecode execution denied outside allowed_roots",
				TargetPath: data.ClassName,
				Params:     reqSummary,
				AuthScope:  authScope,
				Result:     errorResultDetails(pErr),
				HighRisk:   true,
			})
			return nil, pErr
		}
		trace.add("response", "error", "Bytecode execution returned error", map[string]any{
			"error_code":      errCode,
			"error_message":   errMsg,
			"exception_class": data.ExceptionClass,
			"duration_ms":     max(resp.DurationMS, durMS),
		})
	} else {
		trace.add("response", "success", "Bytecode executed in memory", map[string]any{
			"class_name":  data.ClassName,
			"method":      data.Method,
			"result_type": data.ResultType,
			"truncated":   data.Truncated,
			"duration_ms": max(resp.DurationMS, durMS),
		})
		trace.add("complete", "success", "Completed java.bytecode invocation", nil)
	}

	cacheHit := resp.CacheHit
	if useHost {
		cacheHit = m["layer_cache_hit"] == "1" || resp.CacheHit
	}
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelBytecode,
		Action:        "exec",
		Source:        source,
		PluginID:      assets.PluginIDBytecodeLoader,
		LayerID:       layerID,
		PluginVer:     pluginVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: formatBytecodeTarget(data.ClassName, data.Method),
		CacheHit:      cacheHit,
		DurationMS:    max(resp.DurationMS, durMS),
		Truncated:     data.Truncated || data.StackTruncated || data.StdoutTruncated || data.StderrTruncated,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          data,
		Logs:          trace.logs(),
	}
	s.persistJavaExecHistory(site.ID, env, reqSummary)
	s.logActivityWithDetails(ctx, actor, actName, site.ID, data.ClassName, "allow", firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Executed Java bytecode " + env.TargetSummary,
		Params:    reqSummary,
		AuthScope: authScope,
		Result: map[string]any{
			"status":          status,
			"class_name":      data.ClassName,
			"method":          data.Method,
			"parent_kind":     data.ParentKind,
			"chunked_upload":  chunked,
			"exception_class": data.ExceptionClass,
			"error_code":      errCode,
			"duration_ms":     env.DurationMS,
		},
		HighRisk: true,
	})
	return env, nil
}

// ==================== Snippet Compiler & Runner ====================

const (
	maxAutoStubRounds  = 3
	maxAutoStubClasses = 128
)

func (s *Service) compileSnippetInternal(
	ctx context.Context,
	siteID string,
	template string,
	imports []string,
	body string,
	source string,
	sourceName string,
	className string,
	targetRelease int,
	jakarta bool,
	classpathJarsB64 []string,
	stubClasses []javagen.StubClassSpec,
	trace *pluginRunTrace,
) (*JavaSnippetCompileData, []javagen.SnippetCompiledClass, error) {
	if targetRelease <= 0 {
		targetRelease = 8
	}

	wrapped, err := javaexec.WrapSource(javaexec.WrapSourceInput{
		Mode:       template,
		Source:     source,
		Body:       body,
		Imports:    imports,
		SourceName: sourceName,
		ClassName:  className,
	})
	if err != nil {
		return nil, nil, err
	}
	tpl := wrapped.Mode
	compileSrc := wrapped.Source
	resolvedSourceName := wrapped.SourceName
	resolvedClassName := wrapped.ClassName
	bodyStartLine := wrapped.BodyStartLine
	bodyLineCount := wrapped.BodyLineCount
	bodyOriginalStart := max(wrapped.BodyOriginalStart, 1)
	bodyOriginalLineCount := max(wrapped.BodyOriginalLineCount, 1)

	trace.add("compile", "info", "Compiling Java snippet with local ECJ", map[string]any{
		"template":       tpl,
		"source_name":    resolvedSourceName,
		"class_name":     resolvedClassName,
		"target_release": targetRelease,
		"source_bytes":   len(compileSrc),
		"stub_classes":   len(stubClasses),
	})

	cliResp, err := javagen.DefaultRunner().CompileSnippet(ctx, javagen.SnippetCompileCLIRequest{
		Source:           compileSrc,
		SourceName:       resolvedSourceName,
		ClassName:        resolvedClassName,
		TargetRelease:    targetRelease,
		Jakarta:          jakarta,
		ClasspathJarsB64: classpathJarsB64,
		StubClasses:      stubClasses,
	}, javagen.DefaultSnippetCompileTO)
	if err != nil {
		trace.add("compile", "error", "Local ECJ invocation failed", map[string]any{"error_code": errorCodeOf(err), "error_message": err.Error()})
		return nil, nil, err
	}

	maxBodyLines := max(bodyLineCount, 1)
	var firstMappedPhysLine, firstMappedUserLine int
	diags := make([]JavaSnippetDiagnosticInfo, 0, len(cliResp.Diagnostics))
	for _, d := range cliResp.Diagnostics {
		info := JavaSnippetDiagnosticInfo{
			Kind:    d.Kind,
			Line:    d.Line,
			Column:  d.Column,
			Code:    d.Code,
			Message: d.Message,
		}
		if tpl == "body" && bodyStartLine > 0 && d.Line >= bodyStartLine {
			if d.Line <= bodyStartLine+maxBodyLines || strings.EqualFold(d.Kind, "ERROR") {
				info.UserLine = min((d.Line-bodyStartLine)+bodyOriginalStart, bodyOriginalLineCount)
				if firstMappedUserLine == 0 && strings.EqualFold(d.Kind, "ERROR") {
					firstMappedPhysLine = d.Line
					firstMappedUserLine = info.UserLine
				}
			}
		}
		diags = append(diags, info)
	}
	if firstMappedUserLine == 0 {
		for _, d := range diags {
			if d.UserLine > 0 {
				firstMappedPhysLine = d.Line
				firstMappedUserLine = d.UserLine
				break
			}
		}
	}

	data := &JavaSnippetCompileData{
		Template:             tpl,
		CompilerEngine:       firstNonEmpty(cliResp.CompilerEngine, "ecj"),
		TargetRelease:        firstPositiveInt(cliResp.TargetRelease, targetRelease),
		PrimaryClass:         resolvedClassName,
		ClassCount:           cliResp.ClassCount,
		TotalBytes:           cliResp.TotalBytes,
		BodyStartLine:        bodyStartLine,
		BodyLineCount:        bodyLineCount,
		GeneratedSource:      compileSrc,
		Diagnostics:          diags,
		Classes:              make([]JavaSnippetClassMeta, 0, len(cliResp.Classes)),
		CompileMS:            cliResp.DurationMS,
		UnresolvedTypes:      cliResp.UnresolvedTypes,
		GeneratedStubClasses: cliResp.GeneratedStubClasses,
	}

	if !cliResp.OK {
		errMsg := firstNonEmpty(cliResp.ErrorMessage, "compilation failed")
		if firstMappedUserLine > 0 && firstMappedPhysLine > 0 {
			physPrefix := fmt.Sprintf("line %d:", firstMappedPhysLine)
			userPrefix := fmt.Sprintf("line %d:", firstMappedUserLine)
			errMsg = strings.Replace(errMsg, physPrefix, userPrefix, 1)
		}
		trace.add("compile", "error", firstNonEmpty(errMsg, "ECJ compilation failed"), map[string]any{
			"error_code":       cliResp.ErrorCode,
			"diagnostic_count": len(diags),
			"unresolved_types": cliResp.UnresolvedTypes,
			"compile_ms":       cliResp.DurationMS,
		})
		return data, nil, &javaexec.Error{Code: firstNonEmpty(cliResp.ErrorCode, "compile_error"), Message: errMsg}
	}

	// Ensure PrimaryClass matches one of the emitted classes.
	matchedPrimary := false
	for _, c := range cliResp.Classes {
		if c.ClassName == resolvedClassName {
			matchedPrimary = true
			break
		}
	}
	if !matchedPrimary && len(cliResp.Classes) > 0 {
		data.PrimaryClass = cliResp.Classes[0].ClassName
	}

	artID := s.cacheJavaExecArtifact(siteID, data.PrimaryClass, data.TargetRelease, cliResp.Classes)
	data.ArtifactID = artID

	for _, c := range cliResp.Classes {
		meta := JavaSnippetClassMeta{
			ClassName:             c.ClassName,
			SimpleName:            c.SimpleName,
			MajorVersion:          c.MajorVersion,
			SizeBytes:             c.SizeBytes,
			SHA256:                c.SHA256,
			IsPublic:              c.IsPublic,
			IsInterfaceOrAbstract: c.IsInterfaceOrAbstract,
			HasNoArgConstructor:   c.HasNoArgConstructor,
			OverridesToString:     c.OverridesToString,
		}
		if len(cliResp.Classes) == 1 {
			meta.ClassBytesB64 = c.ClassBytesB64
		}
		data.Classes = append(data.Classes, meta)
	}

	trace.add("compile", "success", fmt.Sprintf("Compiled %d class(es) (%d bytes) for Java %d", data.ClassCount, data.TotalBytes, data.TargetRelease), map[string]any{
		"artifact_id":   artID,
		"primary_class": data.PrimaryClass,
		"class_count":   data.ClassCount,
		"total_bytes":   data.TotalBytes,
		"compile_ms":    data.CompileMS,
	})
	return data, cliResp.Classes, nil
}

func parseSourceImportsAndPackage(src string) (pkg string, explicit map[string]string, wildcards []string) {
	explicit = make(map[string]string)
	for rawLine := range strings.SplitSeq(src, "\n") {
		line := strings.TrimSpace(rawLine)
		if rest, ok := strings.CutPrefix(line, "package "); ok {
			if before, _, hasSemi := strings.Cut(strings.TrimSpace(rest), ";"); hasSemi {
				pkg = strings.TrimSpace(before)
			}
			continue
		}
		rest, ok := strings.CutPrefix(line, "import ")
		if !ok {
			continue
		}
		rest = strings.TrimSpace(rest)
		if afterStatic, isStatic := strings.CutPrefix(rest, "static "); isStatic {
			rest = strings.TrimSpace(afterStatic)
		}
		if before, _, hasSemi := strings.Cut(rest, ";"); hasSemi {
			rest = strings.TrimSpace(before)
		}
		if rest == "" {
			continue
		}
		if before, isWildcard := strings.CutSuffix(rest, ".*"); isWildcard {
			if before != "" {
				wildcards = append(wildcards, before)
			}
			continue
		}
		if idx := strings.LastIndexByte(rest, '.'); idx >= 0 && idx+1 < len(rest) {
			simple := rest[idx+1:]
			explicit[simple] = rest
		}
	}
	return pkg, explicit, wildcards
}

func isUpperStart(seg string) bool {
	if seg == "" {
		return false
	}
	return unicode.IsUpper(rune(seg[0]))
}

func resolveStubCandidateClasses(generatedSrc string, unresolved []string, alreadyFetched map[string]bool) (candidates, wildcardSearchPkgs []string) {
	pkg, explicitImports, wildcards := parseSourceImportsAndPackage(generatedSrc)
	seen := make(map[string]struct{})
	seenWildcard := make(map[string]struct{})
	addCandidate := func(fqcn string) {
		fqcn = strings.TrimSpace(fqcn)
		if fqcn == "" || strings.HasPrefix(fqcn, "java.") {
			return
		}
		if alreadyFetched[fqcn] {
			return
		}
		if _, ok := seen[fqcn]; ok {
			return
		}
		seen[fqcn] = struct{}{}
		candidates = append(candidates, fqcn)
	}
	addWildcardPkg := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || strings.HasPrefix(p, "java.") {
			return
		}
		if _, ok := seenWildcard[p]; ok {
			return
		}
		seenWildcard[p] = struct{}{}
		wildcardSearchPkgs = append(wildcardSearchPkgs, p)
	}

	for _, w := range wildcards {
		for _, u := range unresolved {
			if u == w || u == w+".*" {
				addWildcardPkg(w)
			}
		}
	}

	for _, u := range unresolved {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		if before, ok := strings.CutSuffix(u, ".*"); ok {
			addWildcardPkg(before)
			continue
		}
		if strings.Contains(u, ".") {
			parts := strings.Split(u, ".")
			if len(parts) >= 2 && isUpperStart(parts[0]) {
				// Possibly Outer.Inner where Outer was imported explicitly or via wildcard.
				if fullOuter, ok := explicitImports[parts[0]]; ok {
					addCandidate(fullOuter + "$" + strings.Join(parts[1:], "$"))
				}
				if pkg != "" {
					addCandidate(pkg + "." + strings.Join(parts, "$"))
				}
				for _, w := range wildcards {
					addCandidate(w + "." + strings.Join(parts, "$"))
				}
			}
			addCandidate(u)
			if len(parts) >= 3 && isUpperStart(parts[len(parts)-1]) && isUpperStart(parts[len(parts)-2]) {
				// e.g. com.acme.Outer.Inner -> com.acme.Outer$Inner
				nested := strings.Join(parts[:len(parts)-1], ".") + "$" + parts[len(parts)-1]
				addCandidate(nested)
			}
			continue
		}
		// Simple class name
		if full, ok := explicitImports[u]; ok {
			addCandidate(full)
		}
		if pkg != "" {
			addCandidate(pkg + "." + u)
		}
		for _, w := range wildcards {
			addCandidate(w + "." + u)
		}
	}
	return candidates, wildcardSearchPkgs
}

func (s *Service) fetchRemoteStubMetadata(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	candidates []string,
	wildcardPkgs []string,
	loaderID string,
	remainingBudget int,
) ([]javagen.StubClassSpec, int64, error) {
	started := time.Now()
	allCandidates := append([]string(nil), candidates...)
	seen := make(map[string]struct{}, len(allCandidates))
	for _, c := range allCandidates {
		seen[c] = struct{}{}
	}
	for _, wp := range wildcardPkgs {
		searchReq := javainspector.ClassesSearchRequest{
			Pattern:  wp + ".*",
			Match:    "glob",
			LoaderID: loaderID,
			Source:   "all",
			Page:     1,
			PageSize: 32,
		}
		searchArgs, serr := javainspector.EncodeClassesSearchArgs(searchReq)
		if serr != nil {
			continue
		}
		sResp, rerr := s.invokeJavaExecHostLayer(ctx, site, keys, pc, javainspector.InternalClassesID, javainspector.PluginVer, searchArgs, javainspector.DefaultReadTimeoutMS)
		if rerr != nil || sResp == nil || !sResp.OK {
			continue
		}
		decoded, _, _, derr := javainspector.DecodeJSONPayload(sResp.Data)
		if derr != nil {
			continue
		}
		if rawList, ok := decoded["classes"].([]any); ok {
			for _, rawItem := range rawList {
				m, ok := rawItem.(map[string]any)
				if !ok {
					continue
				}
				cn, _ := m["class_name"].(string)
				cn = strings.TrimSpace(cn)
				if cn == "" {
					continue
				}
				if _, dup := seen[cn]; dup {
					continue
				}
				seen[cn] = struct{}{}
				allCandidates = append(allCandidates, cn)
			}
		}
	}
	if len(allCandidates) == 0 {
		return nil, time.Since(started).Milliseconds(), nil
	}
	if remainingBudget <= 0 {
		return nil, time.Since(started).Milliseconds(), nil
	}
	if remainingBudget > maxAutoStubClasses {
		remainingBudget = maxAutoStubClasses
	}
	req := javainspector.ClassesStubMetadataRequest{
		ClassNames: allCandidates,
		LoaderID:   loaderID,
		MaxDepth:   2,
		MaxClasses: remainingBudget,
	}
	args, err := javainspector.EncodeClassesStubMetadataArgs(req)
	if err != nil {
		return nil, time.Since(started).Milliseconds(), err
	}
	resp, err := s.invokeJavaExecHostLayer(ctx, site, keys, pc, javainspector.InternalClassesID, javainspector.PluginVer, args, javainspector.DefaultReadTimeoutMS)
	if err != nil {
		return nil, time.Since(started).Milliseconds(), err
	}
	if !resp.OK {
		return nil, time.Since(started).Milliseconds(), &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
	}
	decoded, _, _, err := javainspector.DecodeJSONPayload(resp.Data)
	if err != nil {
		return nil, time.Since(started).Milliseconds(), err
	}
	rawClasses, ok := decoded["classes"]
	if !ok {
		return nil, time.Since(started).Milliseconds(), nil
	}
	b, err := json.Marshal(rawClasses)
	if err != nil {
		return nil, time.Since(started).Milliseconds(), err
	}
	var specs []javagen.StubClassSpec
	if err := json.Unmarshal(b, &specs); err != nil {
		return nil, time.Since(started).Milliseconds(), err
	}
	return specs, time.Since(started).Milliseconds(), nil
}

func (s *Service) compileSnippetWithAutoStub(
	ctx context.Context,
	site *store.Site,
	parent javaexec.ParentSpec,
	autoStub bool,
	template string,
	imports []string,
	body string,
	source string,
	sourceName string,
	className string,
	targetRelease int,
	jakarta bool,
	cpJars []string,
	trace *pluginRunTrace,
	existingCall *remotePluginCall,
) (*JavaSnippetCompileData, []javagen.SnippetCompiledClass, error) {
	compileData, compiledClasses, compileErr := s.compileSnippetInternal(
		ctx, site.ID, template, imports, body, source, sourceName, className,
		targetRelease, jakarta, cpJars, nil, trace,
	)
	if compileErr == nil || compileData == nil || !autoStub || len(compileData.UnresolvedTypes) == 0 {
		return compileData, compiledClasses, compileErr
	}
	if strings.TrimSpace(site.Endpoint) == "" && existingCall == nil {
		return compileData, compiledClasses, compileErr
	}

	var ownedCall *remotePluginCall
	call := existingCall
	if call == nil {
		c, cerr := s.newRemotePluginClient(ctx, site.ID, max(s.pingTimeout, 15*time.Second))
		if cerr != nil {
			trace.add("compile", "warn", "Auto-stub skipped: target session unavailable", map[string]any{"error": cerr.Error()})
			return compileData, compiledClasses, compileErr
		}
		ownedCall = c
		call = c
		defer ownedCall.cancel()
	}

	loaderID := ""
	if parent.Kind == "loader" {
		loaderID = strings.TrimSpace(parent.LoaderID)
	}

	collectedMap := make(map[string]javagen.StubClassSpec)
	attemptedCandidates := make(map[string]bool)
	var totalStubFetchMS int64

	for round := 1; round <= maxAutoStubRounds; round++ {
		if len(compileData.UnresolvedTypes) == 0 || len(collectedMap) >= maxAutoStubClasses {
			break
		}
		candidates, wildcardPkgs := resolveStubCandidateClasses(compileData.GeneratedSource, compileData.UnresolvedTypes, attemptedCandidates)
		if len(candidates) == 0 && len(wildcardPkgs) == 0 {
			break
		}
		for _, c := range candidates {
			attemptedCandidates[c] = true
		}

		trace.add("compile", "info", fmt.Sprintf("Auto-stub round %d: fetching metadata from target JVM", round), map[string]any{
			"candidates":    candidates,
			"wildcard_pkgs": wildcardPkgs,
			"loader_id":     loaderID,
		})
		specs, fetchMS, ferr := s.fetchRemoteStubMetadata(
			call.ctx, call.site, call.keys, call.sess,
			candidates, wildcardPkgs, loaderID,
			maxAutoStubClasses-len(collectedMap),
		)
		totalStubFetchMS += fetchMS
		if ferr != nil {
			trace.add("compile", "warn", fmt.Sprintf("Auto-stub round %d metadata fetch failed: %s", round, ferr.Error()), nil)
			break
		}
		added := 0
		for _, sp := range specs {
			cn := strings.TrimSpace(sp.ClassName)
			if cn == "" {
				continue
			}
			if _, exists := collectedMap[cn]; exists {
				continue
			}
			if len(collectedMap) >= maxAutoStubClasses {
				break
			}
			collectedMap[cn] = sp
			added++
		}
		if added == 0 {
			trace.add("compile", "info", fmt.Sprintf("Auto-stub round %d yielded no new classes; stopping", round), nil)
			break
		}

		stubNames := make([]string, 0, len(collectedMap))
		for cn := range collectedMap {
			stubNames = append(stubNames, cn)
		}
		sort.Strings(stubNames)
		stubSlice := make([]javagen.StubClassSpec, 0, len(stubNames))
		for _, cn := range stubNames {
			stubSlice = append(stubSlice, collectedMap[cn])
		}

		compileData, compiledClasses, compileErr = s.compileSnippetInternal(
			ctx, site.ID, template, imports, body, source, sourceName, className,
			targetRelease, jakarta, cpJars, stubSlice, trace,
		)
		if compileData != nil {
			compileData.StubFetchMS = totalStubFetchMS
			if len(compileData.GeneratedStubClasses) == 0 && len(stubNames) > 0 {
				compileData.GeneratedStubClasses = stubNames
			}
		}
		if compileErr == nil {
			trace.add("compile", "success", fmt.Sprintf("Auto-stub succeeded on round %d with %d stub class(es)", round, len(stubSlice)), map[string]any{
				"generated_stub_classes": stubNames,
				"stub_fetch_ms":          totalStubFetchMS,
			})
			break
		}
	}

	if compileData != nil && totalStubFetchMS > 0 {
		compileData.StubFetchMS = totalStubFetchMS
	}
	return compileData, compiledClasses, compileErr
}

func (s *Service) inferSiteDefaultTargetRelease(site *store.Site) int {
	if site != nil && site.Capabilities != nil {
		if v := strings.TrimSpace(site.Capabilities.Runtime.Version); v != "" {
			if rel := parseJavaMajorFromVersionString(v); rel > 0 {
				return javaexec.RecommendedTargetRelease(rel)
			}
		}
	}
	return 8
}

func (s *Service) rememberSiteProbedJakarta(siteID string, probeMap map[string]string) {
	if siteID == "" || len(probeMap) == 0 {
		return
	}
	var val *bool
	if probeMap["jakarta_servlet"] == "1" && probeMap["javax_servlet"] != "1" {
		t := true
		val = &t
	} else if probeMap["javax_servlet"] == "1" && probeMap["jakarta_servlet"] != "1" {
		f := false
		val = &f
	}
	if val == nil {
		return
	}
	s.mu.Lock()
	if cur := s.pluginClients[siteID]; cur != nil {
		cur.probedJakarta = val
	}
	s.mu.Unlock()
}

func (s *Service) cachedSiteProbedJakarta(siteID string) *bool {
	if siteID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur := s.pluginClients[siteID]; cur != nil && cur.probedJakarta != nil {
		v := *cur.probedJakarta
		return &v
	}
	return nil
}

func (s *Service) inferSiteJakarta(site *store.Site) bool {
	if site == nil {
		return false
	}
	if probed := s.cachedSiteProbedJakarta(site.ID); probed != nil {
		return *probed
	}
	if site.Capabilities == nil {
		return false
	}
	caps := site.Capabilities.Capabilities
	if strings.Contains(strings.ToLower(caps.HostTrack), "jakarta") {
		return true
	}
	return (caps.RuntimeFlags & 132) != 0
}

func parseJavaMajorFromVersionString(ver string) int {
	clean := strings.TrimSpace(ver)
	if rest, ok := strings.CutPrefix(clean, "1."); ok {
		if idx := strings.IndexAny(rest, "._-"); idx >= 0 {
			rest = rest[:idx]
		}
		if minor, err := strconv.Atoi(rest); err == nil && minor >= 5 {
			return 44 + minor
		}
	}
	if idx := strings.IndexAny(clean, "._-+"); idx >= 0 {
		clean = clean[:idx]
	}
	if major, err := strconv.Atoi(clean); err == nil && major >= 5 {
		return 44 + major
	}
	return 0
}

func resolveSnippetTemplate(template, mode string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(template))
	m := strings.ToLower(strings.TrimSpace(mode))
	if t != "" && m != "" && t != m {
		return "", &javaexec.Error{
			Code:    "invalid_input",
			Message: fmt.Sprintf("conflicting snippet template %q and mode %q", template, mode),
		}
	}
	resolved := t
	if resolved == "" {
		resolved = m
	}
	if resolved != "" && resolved != "auto" && resolved != "body" && resolved != "class" {
		return "", &javaexec.Error{
			Code:    "invalid_input",
			Message: fmt.Sprintf("unsupported snippet template %q (expected auto, body, or class)", resolved),
		}
	}
	return resolved, nil
}

func (s *Service) CompileJavaSnippet(ctx context.Context, actor Actor, siteID string, in JavaSnippetCompileInput) (*JavaExecEnvelope, error) {
	source := "java_exec"
	actName := "java.code_exec.snippet.compile"
	if actor.Type == "mcp" {
		source = "run_java_snippet"
		actName = "mcp.run_java_snippet"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	site, err := s.requireJavaSite(ctx, siteID)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, actName, siteID, in.ClassName, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary: "Java snippet compilation rejected",
			Params: map[string]any{
				"template":       in.Template,
				"target_release": in.TargetRelease,
				"compile_only":   true,
			},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
		})
		return nil, err
	}
	resolvedTpl, err := resolveSnippetTemplate(in.Template, in.Mode)
	if err != nil {
		return nil, err
	}
	in.Template = resolvedTpl
	targetRelease := in.TargetRelease
	autoRelease := targetRelease <= 0
	if autoRelease {
		targetRelease = s.inferSiteDefaultTargetRelease(site)
	}
	allowedRoots := allowedRootsFromScope(authScope)
	needCompileJakartaProbe := s.cachedSiteProbedJakarta(site.ID) == nil &&
		strings.TrimSpace(site.Endpoint) != "" &&
		(site.Capabilities == nil ||
			(!strings.Contains(strings.ToLower(site.Capabilities.Capabilities.HostTrack), "jakarta") &&
				(site.Capabilities.Capabilities.RuntimeFlags&132) == 0))
	if needCompileJakartaProbe {
		probeCtx, probeCancel := context.WithTimeout(ctx, 2*time.Second)
		if call, cerr := s.newRemotePluginClient(probeCtx, site.ID, 2*time.Second); cerr == nil {
			probeArgs := map[string]any{"action": []byte("probe")}
			applyAllowedRootsArg(probeArgs, allowedRoots)
			if probeResp, perr := s.invokeJavaExecHost(call.ctx, call.site, call.keys, call.sess, probeArgs, 2000); perr == nil && probeResp != nil && probeResp.OK {
				probeMap := ntlvStringMap(probeResp.Data)
				if probeMap["ok"] != "0" {
					s.rememberSiteProbedJakarta(site.ID, probeMap)
					if autoRelease {
						if cm, convErr := strconv.Atoi(probeMap["class_major"]); convErr == nil && cm > 0 {
							targetRelease = javaexec.RecommendedTargetRelease(cm)
						}
					}
				}
			}
			call.cancel()
		}
		probeCancel()
	}

	var parentSpec javaexec.ParentSpec
	var parentJarIDs []string
	if in.Parent != nil {
		parentCopy := *in.Parent
		kind := strings.ToLower(strings.TrimSpace(parentCopy.Kind))
		if (kind == "jar" || kind == "jars") && len(parentCopy.EffectiveJarIDs()) == 0 {
			if merged := javaexec.SplitJarIDRefs(in.ParentJarID, in.ParentJarIDs); len(merged) > 0 {
				parentCopy.JarIDs = merged
			}
		}
		normParent, perr := javaexec.NormalizeParentSpec(&parentCopy)
		if perr != nil {
			return nil, perr
		}
		parentSpec = normParent
		if normParent.Kind == "jar" || normParent.Kind == "jars" {
			parentJarIDs = normParent.EffectiveJarIDs()
		}
	} else {
		parentSpec = javaexec.ParentSpec{Kind: "tccl"}
		parentJarIDs = javaexec.SplitJarIDRefs(in.ParentJarID, in.ParentJarIDs)
	}

	trace := newPluginRunTrace()
	var cpJars []string
	totalCPBytes := 0
	if strings.TrimSpace(in.ClasspathJarB64) != "" {
		rawCP, _, derr := javaexec.DecodeClassBytes(in.ClasspathJarB64, "", javaexec.MaxJARMemoryBytes)
		if derr != nil {
			return nil, derr
		}
		cpJars = append(cpJars, base64.StdEncoding.EncodeToString(rawCP))
		totalCPBytes += len(rawCP)
	}
	hasExplicitCP := len(cpJars) > 0
	if len(parentJarIDs) > javaexec.MaxSnippetClasspathJARs {
		return nil, &javaexec.Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("too many classpath JARs (max %d)", javaexec.MaxSnippetClasspathJARs),
		}
	}
	for _, parentJarID := range parentJarIDs {
		if !hasExplicitCP {
			raw, _, jerr := s.resolveLoadedJarForCompile(ctx, site.ID, parentJarID, allowedRoots)
			if jerr != nil {
				if code, _ := javaexec.IsErrorCode(jerr); code == "path_not_allowed" {
					s.logActivityWithDetails(ctx, actor, actName, site.ID, parentJarID, "deny", "path_not_allowed", &store.ActivityDetails{
						Summary:    "Java snippet parent JAR denied outside allowed_roots",
						TargetPath: parentJarID,
						Params:     map[string]any{"parent_jar_id": parentJarID, "compile_only": true},
						AuthScope:  authScope,
						Result:     errorResultDetails(jerr),
					})
				}
				return nil, jerr
			}
			if len(raw) > 0 {
				if len(cpJars) >= javaexec.MaxSnippetClasspathJARs {
					return nil, &javaexec.Error{
						Code:    "invalid_argument",
						Message: fmt.Sprintf("too many classpath JARs (max %d)", javaexec.MaxSnippetClasspathJARs),
					}
				}
				if totalCPBytes+len(raw) > javaexec.MaxJARMemoryBytes {
					return nil, &javaexec.Error{
						Code:    "payload_too_large",
						Message: "combined compile classpath JARs exceed 16 MiB limit",
					}
				}
				cpJars = append(cpJars, base64.StdEncoding.EncodeToString(raw))
				totalCPBytes += len(raw)
			}
		} else {
			if cerr := s.checkCachedDiskJarAllowedRoots(site.ID, parentJarID, allowedRoots); cerr != nil {
				s.logActivityWithDetails(ctx, actor, actName, site.ID, parentJarID, "deny", "path_not_allowed", &store.ActivityDetails{
					Summary:    "Java snippet parent JAR denied outside allowed_roots",
					TargetPath: parentJarID,
					Params:     map[string]any{"parent_jar_id": parentJarID, "compile_only": true},
					AuthScope:  authScope,
					Result:     errorResultDetails(cerr),
				})
				return nil, cerr
			}
			if len(allowedRoots) > 0 && !s.isKnownAllowedJarHandle(site.ID, parentJarID, allowedRoots) {
				if _, herr := s.resolveParentJarSHAForSite(ctx, site.ID, parentJarID, allowedRoots); herr != nil {
					if code, _ := javaexec.IsErrorCode(herr); code == "path_not_allowed" {
						s.logActivityWithDetails(ctx, actor, actName, site.ID, parentJarID, "deny", "path_not_allowed", &store.ActivityDetails{
							Summary:    "Java snippet parent JAR denied outside allowed_roots",
							TargetPath: parentJarID,
							Params:     map[string]any{"parent_jar_id": parentJarID, "compile_only": true},
							AuthScope:  authScope,
							Result:     errorResultDetails(herr),
						})
					}
					return nil, herr
				}
			}
			if rawParent, _ := s.lookupLoadedJarBytes(site.ID, parentJarID); len(rawParent) > 0 {
				if len(cpJars) >= javaexec.MaxSnippetClasspathJARs {
					return nil, &javaexec.Error{
						Code:    "invalid_argument",
						Message: fmt.Sprintf("too many classpath JARs (max %d)", javaexec.MaxSnippetClasspathJARs),
					}
				}
				if totalCPBytes+len(rawParent) > javaexec.MaxJARMemoryBytes {
					return nil, &javaexec.Error{
						Code:    "payload_too_large",
						Message: "combined compile classpath JARs exceed 16 MiB limit",
					}
				}
				cpJars = append(cpJars, base64.StdEncoding.EncodeToString(rawParent))
				totalCPBytes += len(rawParent)
			}
		}
	}
	autoStub := in.AutoStub == nil || *in.AutoStub
	compileData, _, compileErr := s.compileSnippetWithAutoStub(
		ctx, site, parentSpec, autoStub,
		in.Template, in.Imports, in.Body, in.Source, in.SourceName, in.ClassName,
		targetRelease, s.inferSiteJakarta(site), cpJars, trace, nil,
	)
	if compileErr != nil && compileData == nil {
		s.logActivityWithDetails(ctx, actor, actName, site.ID, in.ClassName, "allow", errorCodeOf(compileErr), &store.ActivityDetails{
			Summary: "Java snippet compilation failed",
			Params: map[string]any{
				"template":       in.Template,
				"target_release": targetRelease,
				"compile_only":   true,
			},
			Result: errorResultDetails(compileErr),
		})
		return nil, compileErr
	}
	status := "ok"
	var errCode, errMsg string
	if compileErr != nil {
		status = "error"
		errCode = errorCodeOf(compileErr)
		if je, ok := errors.AsType[*javaexec.Error](compileErr); ok {
			errMsg = je.Message
		} else {
			errMsg = compileErr.Error()
		}
	} else {
		trace.add("complete", "success", "Compilation finished without running on target", nil)
	}
	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelSnippet,
		Action:        "compile",
		Source:        source,
		PluginID:      javaexec.SnippetPluginID,
		PluginVer:     javaexec.SnippetPluginVer,
		RunID:         trace.runID,
		Status:        status,
		TargetSummary: compileData.PrimaryClass,
		DurationMS:    compileData.CompileMS,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          compileData,
		Logs:          trace.logs(),
	}
	s.persistJavaExecHistory(site.ID, env, map[string]any{
		"template":       compileData.Template,
		"target_release": compileData.TargetRelease,
		"source_name":    in.SourceName,
		"class_name":     in.ClassName,
		"imports":        in.Imports,
		"body":           in.Body,
		"source":         in.Source,
	})
	s.logActivityWithDetails(ctx, actor, actName, site.ID, compileData.PrimaryClass, "allow", firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary: "Compiled Java snippet (" + compileData.Template + ")",
		Params: map[string]any{
			"template":       compileData.Template,
			"target_release": compileData.TargetRelease,
			"compile_only":   true,
		},
		Result: map[string]any{
			"status":      status,
			"class_count": compileData.ClassCount,
			"artifact_id": compileData.ArtifactID,
			"error_code":  errCode,
		},
	})
	return env, nil
}

func (s *Service) RunJavaSnippet(ctx context.Context, actor Actor, siteID string, in JavaSnippetRunInput) (*JavaExecEnvelope, error) {
	source := "java_exec"
	actName := "java.code_exec.snippet.run"
	if actor.Type == "mcp" {
		source = "run_java_snippet"
		actName = "mcp.run_java_snippet"
	}
	if customSource := strings.TrimSpace(in.historySource); customSource != "" {
		source = customSource
	}
	logSnippetActivity := func(targetSiteID, targetPath, decision, resultCode string, details *store.ActivityDetails) {
		if in.skipActivityAudit {
			return
		}
		s.logActivityWithDetails(ctx, actor, actName, targetSiteID, targetPath, decision, resultCode, details)
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	if _, err := s.requireJavaSite(ctx, siteID); err != nil {
		logSnippetActivity(siteID, in.ClassName, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java snippet execution rejected",
			Params:    map[string]any{"template": in.Template, "class_name": in.ClassName},
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	resolvedTpl, err := resolveSnippetTemplate(in.Template, in.Mode)
	if err != nil {
		return nil, err
	}
	in.Template = resolvedTpl
	trace := newPluginRunTrace()

	parent, err := javaexec.NormalizeParentSpec(in.Parent)
	if err != nil {
		return nil, err
	}
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 {
		timeoutMS = javaexec.DefaultSnippetTimeoutMS
	}
	if timeoutMS > javaexec.MaxSnippetTimeoutMS {
		timeoutMS = javaexec.MaxSnippetTimeoutMS
	}
	reqSummary := map[string]any{
		"template":       in.Template,
		"source_name":    in.SourceName,
		"class_name":     in.ClassName,
		"imports":        in.Imports,
		"body":           in.Body,
		"source":         in.Source,
		"method":         in.Method,
		"args":           in.Args,
		"params":         in.Params,
		"parent":         parent,
		"object_handle":  strings.TrimSpace(in.ObjectHandle),
		"target_release": in.TargetRelease,
		"timeout_ms":     timeoutMS,
	}
	if pluginID := strings.TrimSpace(in.scriptPluginID); pluginID != "" {
		reqSummary["plugin_id"] = pluginID
	}
	if pluginName := strings.TrimSpace(in.scriptPluginName); pluginName != "" {
		reqSummary["plugin_name"] = pluginName
	}
	trace.add("prepare", "info", "Preparing Java snippet compile & run", map[string]any{
		"template":       in.Template,
		"parent":         parent.Kind,
		"target_release": in.TargetRelease,
		"timeout_ms":     timeoutMS,
	})

	callTimeout := max(s.fileTimeout, time.Duration(timeoutMS)*time.Millisecond+12*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, callTimeout)
	if err != nil {
		logSnippetActivity(siteID, in.ClassName, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java snippet execution denied or failed",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	allowedRoots := allowedRootsFromScope(authScope)
	targetRelease := in.TargetRelease
	autoRelease := targetRelease <= 0
	if autoRelease {
		targetRelease = s.inferSiteDefaultTargetRelease(site)
	}
	hostTrack := ""
	runtimeVersion := ""
	if site.Capabilities != nil {
		hostTrack = site.Capabilities.Capabilities.HostTrack
		runtimeVersion = strings.TrimSpace(site.Capabilities.Runtime.Version)
	}
	needReleaseProbe := autoRelease && runtimeVersion == ""
	needJakartaProbe := s.cachedSiteProbedJakarta(site.ID) == nil && !strings.Contains(strings.ToLower(hostTrack), "jakarta")
	if needReleaseProbe || needJakartaProbe {
		probeArgs := map[string]any{"action": []byte("probe")}
		applyAllowedRootsArg(probeArgs, allowedRoots)
		if probeResp, perr := s.invokeJavaExecHost(reqCtx, site, keys, pc, probeArgs, 8000); perr == nil && probeResp != nil && probeResp.OK {
			probeMap := ntlvStringMap(probeResp.Data)
			if probeMap["ok"] != "0" {
				s.rememberSiteProbedJakarta(site.ID, probeMap)
				if autoRelease {
					if cm, convErr := strconv.Atoi(probeMap["class_major"]); convErr == nil && cm > 0 {
						targetRelease = javaexec.RecommendedTargetRelease(cm)
					}
				}
			}
		}
	}

	var cpJars []string
	totalCPBytes := 0
	var expectedParentJarSHAs []string
	hasExpectedParentSHA := false
	if strings.TrimSpace(in.ClasspathJarB64) != "" {
		rawCP, _, derr := javaexec.DecodeClassBytes(in.ClasspathJarB64, "", javaexec.MaxJARMemoryBytes)
		if derr != nil {
			return nil, derr
		}
		cpJars = append(cpJars, base64.StdEncoding.EncodeToString(rawCP))
		totalCPBytes += len(rawCP)
	}
	if parent.Kind == "jar" || parent.Kind == "jars" {
		jarIDs := parent.EffectiveJarIDs()
		if len(jarIDs) > javaexec.MaxSnippetClasspathJARs {
			return nil, &javaexec.Error{
				Code:    "invalid_argument",
				Message: fmt.Sprintf("too many classpath JARs (max %d)", javaexec.MaxSnippetClasspathJARs),
			}
		}
		expectedParentJarSHAs = make([]string, len(jarIDs))
		hasExplicitCP := len(cpJars) > 0
		returnParentErrEnvelope := func(targetJarID string, jerr error) (*JavaExecEnvelope, error) {
			errCode := errorCodeOf(jerr)
			if errCode == "path_not_allowed" {
				logSnippetActivity(site.ID, targetJarID, "deny", "path_not_allowed", &store.ActivityDetails{
					Summary:    "Java snippet parent JAR denied outside allowed_roots",
					TargetPath: targetJarID,
					Params:     reqSummary,
					AuthScope:  authScope,
					Result:     errorResultDetails(jerr),
					HighRisk:   true,
				})
				return nil, jerr
			}
			if errCode == "jar_digest_mismatch" || errCode == "handle_not_found" {
				errMsg := jerr.Error()
				if je, ok := errors.AsType[*javaexec.Error](jerr); ok {
					errMsg = je.Message
				}
				env := &JavaExecEnvelope{
					Panel:         javaexec.PanelSnippet,
					Action:        "run",
					Source:        source,
					PluginID:      javaexec.SnippetPluginID,
					LayerID:       assets.PluginIDJavaCodeExecSnippetRunner,
					PluginVer:     javaexec.SnippetPluginVer,
					RunID:         trace.runID,
					Status:        "error",
					TargetSummary: targetJarID,
					ErrorCode:     errCode,
					ErrorMessage:  errMsg,
					Data:          JavaSnippetRunData{ParentKind: parent.Kind},
					Logs:          trace.logs(),
				}
				s.persistJavaExecHistory(site.ID, env, reqSummary)
				logSnippetActivity(site.ID, targetJarID, "allow", errCode, &store.ActivityDetails{
					Summary:   "Java snippet parent JAR check failed",
					Params:    reqSummary,
					AuthScope: authScope,
					Result:    map[string]any{"error_code": errCode, "error_message": errMsg},
					HighRisk:  true,
				})
				return env, nil
			}
			return nil, jerr
		}

		for i, jid := range jarIDs {
			if !hasExplicitCP {
				rawCP, sha, jerr := s.fetchOrLookupLoadedJarForCompile(reqCtx, site, keys, pc, jid, allowedRoots)
				if jerr != nil {
					return returnParentErrEnvelope(jid, jerr)
				}
				if len(rawCP) > 0 {
					if len(cpJars) >= javaexec.MaxSnippetClasspathJARs {
						return nil, &javaexec.Error{
							Code:    "invalid_argument",
							Message: fmt.Sprintf("too many classpath JARs (max %d)", javaexec.MaxSnippetClasspathJARs),
						}
					}
					if totalCPBytes+len(rawCP) > javaexec.MaxJARMemoryBytes {
						return nil, &javaexec.Error{
							Code:    "payload_too_large",
							Message: "combined compile classpath JARs exceed 16 MiB limit",
						}
					}
					cpJars = append(cpJars, base64.StdEncoding.EncodeToString(rawCP))
					totalCPBytes += len(rawCP)
				}
				if sha != "" {
					expectedParentJarSHAs[i] = sha
					hasExpectedParentSHA = true
				}
			} else {
				if cerr := s.checkCachedDiskJarAllowedRoots(site.ID, jid, allowedRoots); cerr != nil {
					return returnParentErrEnvelope(jid, cerr)
				}
				rawParent, cachedSHA := s.lookupLoadedJarBytes(site.ID, jid)
				if cachedSHA == "" {
					cachedSHA = s.lookupLoadedJarSHA(site.ID, jid)
				}
				if cachedSHA == "" || (len(allowedRoots) > 0 && !s.isKnownAllowedJarHandle(site.ID, jid, allowedRoots)) {
					hostSHA, herr := s.lookupParentJarSHAFromHost(reqCtx, site, keys, pc, jid, allowedRoots)
					if herr != nil {
						return returnParentErrEnvelope(jid, herr)
					}
					cachedSHA = hostSHA
				}
				if len(rawParent) > 0 {
					if len(cpJars) >= javaexec.MaxSnippetClasspathJARs {
						return nil, &javaexec.Error{
							Code:    "invalid_argument",
							Message: fmt.Sprintf("too many classpath JARs (max %d)", javaexec.MaxSnippetClasspathJARs),
						}
					}
					if totalCPBytes+len(rawParent) > javaexec.MaxJARMemoryBytes {
						return nil, &javaexec.Error{
							Code:    "payload_too_large",
							Message: "combined compile classpath JARs exceed 16 MiB limit",
						}
					}
					cpJars = append(cpJars, base64.StdEncoding.EncodeToString(rawParent))
					totalCPBytes += len(rawParent)
				}
				if cachedSHA != "" {
					expectedParentJarSHAs[i] = cachedSHA
					hasExpectedParentSHA = true
				}
			}
		}
	}

	autoStub := in.AutoStub == nil || *in.AutoStub
	compileData, compiledClasses, compileErr := s.compileSnippetWithAutoStub(
		reqCtx, site, parent, autoStub,
		in.Template, in.Imports, in.Body, in.Source, in.SourceName, in.ClassName,
		targetRelease, s.inferSiteJakarta(site), cpJars, trace, call,
	)
	if compileErr != nil && compileData == nil {
		return nil, compileErr
	}
	if compileErr != nil {
		errCode := errorCodeOf(compileErr)
		errMsg := compileErr.Error()
		if je, ok := errors.AsType[*javaexec.Error](compileErr); ok {
			errMsg = je.Message
		}
		env := &JavaExecEnvelope{
			Panel:         javaexec.PanelSnippet,
			Action:        "run",
			Source:        source,
			PluginID:      javaexec.SnippetPluginID,
			LayerID:       assets.PluginIDJavaCodeExecSnippetRunner,
			PluginVer:     javaexec.SnippetPluginVer,
			RunID:         trace.runID,
			Status:        "error",
			TargetSummary: compileData.PrimaryClass,
			DurationMS:    compileData.CompileMS,
			ErrorCode:     errCode,
			ErrorMessage:  errMsg,
			Data:          JavaSnippetRunData{Compile: *compileData, ClassName: compileData.PrimaryClass, ParentKind: parent.Kind},
			Logs:          trace.logs(),
		}
		s.persistJavaExecHistory(site.ID, env, reqSummary)
		logSnippetActivity(site.ID, compileData.PrimaryClass, "allow", errCode, &store.ActivityDetails{
			Summary:   "Java snippet compilation failed",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    map[string]any{"error_code": errCode, "error_message": errMsg},
			HighRisk:  true,
		})
		return env, nil
	}

	reqMethod := strings.TrimSpace(in.Method)
	if reqMethod == "" {
		reqMethod = "auto"
	}
	execArgs := map[string]any{
		"action":      []byte("run_snippet"),
		"main_class":  []byte(compileData.PrimaryClass),
		"mode":        []byte(compileData.Template),
		"method":      []byte(reqMethod),
		"parent_kind": []byte(parent.Kind),
		"timeout_ms":  []byte(strconv.FormatUint(uint64(timeoutMS), 10)),
	}
	if objectHandle := strings.TrimSpace(in.ObjectHandle); objectHandle != "" {
		execArgs["object_handle"] = []byte(objectHandle)
	}
	if in.DisallowDefaultToString {
		execArgs["allow_default_to_string"] = []byte("0")
	} else if in.AllowDefaultToString {
		execArgs["allow_default_to_string"] = []byte("1")
	}
	applyAllowedRootsArg(execArgs, allowedRoots)
	switch parent.Kind {
	case "jar", "jars":
		if wireRef := parent.WireJarRef(); wireRef != "" {
			execArgs["parent_jar_id"] = []byte(wireRef)
		}
		if hasExpectedParentSHA {
			execArgs["expected_parent_jar_sha256"] = []byte(strings.Join(expectedParentJarSHAs, ","))
		}
	case "loader":
		execArgs["parent_loader_id"] = []byte(parent.LoaderID)
	}

	packedEntries := make([]javaexec.PackedClassEntry, 0, len(compiledClasses))
	for _, cls := range compiledClasses {
		rawBytes, decErr := base64.StdEncoding.DecodeString(cls.ClassBytesB64)
		if decErr != nil {
			return nil, fmt.Errorf("decode compiled class %s: %w", cls.ClassName, decErr)
		}
		packedEntries = append(packedEntries, javaexec.PackedClassEntry{
			ClassName: cls.ClassName,
			Bytes:     rawBytes,
		})
	}

	var extraUploadID string
	if len(packedEntries) == 1 && len(packedEntries[0].Bytes) <= javaexec.MaxSnippetInlinePackBytes {
		execArgs["class_count"] = []byte("1")
		execArgs["class_name_0"] = []byte(packedEntries[0].ClassName)
		execArgs["class_bytes_0"] = packedEntries[0].Bytes
	} else {
		packBytes, packErr := javaexec.PackCompiledClasses(packedEntries)
		if packErr != nil {
			return nil, packErr
		}
		if len(packBytes) > javaexec.MaxSnippetPackTotalBytes {
			errCode := "artifact_too_large"
			errMsg := fmt.Sprintf("compiled classes pack (%d bytes) exceeds 2 MiB direct-run limit; mount artifact %s as an in-memory JAR instead", len(packBytes), compileData.ArtifactID)
			trace.add("artifact", "error", errMsg, map[string]any{
				"artifact_id": compileData.ArtifactID,
				"pack_bytes":  len(packBytes),
				"class_count": len(packedEntries),
			})
			env := &JavaExecEnvelope{
				Panel:         javaexec.PanelSnippet,
				Action:        "run",
				Source:        source,
				PluginID:      javaexec.SnippetPluginID,
				LayerID:       assets.PluginIDJavaCodeExecSnippetRunner,
				PluginVer:     javaexec.SnippetPluginVer,
				RunID:         trace.runID,
				Status:        "error",
				TargetSummary: compileData.PrimaryClass,
				DurationMS:    compileData.CompileMS,
				ErrorCode:     errCode,
				ErrorMessage:  errMsg,
				Data:          JavaSnippetRunData{Compile: *compileData, ClassName: compileData.PrimaryClass, ParentKind: parent.Kind},
				Logs:          trace.logs(),
			}
			s.persistJavaExecHistory(site.ID, env, reqSummary)
			logSnippetActivity(site.ID, compileData.PrimaryClass, "allow", errCode, &store.ActivityDetails{
				Summary:   "Compiled snippet pack exceeds 2 MiB direct-run limit",
				Params:    reqSummary,
				AuthScope: authScope,
				Result:    map[string]any{"error_code": errCode, "error_message": errMsg, "pack_bytes": len(packBytes)},
				HighRisk:  true,
			})
			return env, nil
		}
		if len(packBytes) <= javaexec.MaxSnippetInlinePackBytes {
			execArgs["extra_classes_pack"] = packBytes
		} else {
			uid, uerr := s.uploadChunkedToHost(reqCtx, site, keys, pc, "classes_pack", packBytes, timeoutMS)
			if uerr != nil {
				errCode := errorCodeOf(uerr)
				errMsg := uerr.Error()
				if je, ok := errors.AsType[*javaexec.Error](uerr); ok {
					errMsg = je.Message
				}
				trace.add("artifact", "error", "Chunked classes_pack upload failed", map[string]any{
					"error_code":    errCode,
					"error_message": errMsg,
					"pack_bytes":    len(packBytes),
				})
				env := &JavaExecEnvelope{
					Panel:         javaexec.PanelSnippet,
					Action:        "run",
					Source:        source,
					PluginID:      javaexec.SnippetPluginID,
					LayerID:       assets.PluginIDJavaCodeExecSnippetRunner,
					PluginVer:     javaexec.SnippetPluginVer,
					RunID:         trace.runID,
					Status:        "error",
					TargetSummary: compileData.PrimaryClass,
					DurationMS:    compileData.CompileMS,
					ErrorCode:     errCode,
					ErrorMessage:  errMsg,
					Data:          JavaSnippetRunData{Compile: *compileData, ClassName: compileData.PrimaryClass, ParentKind: parent.Kind},
					Logs:          trace.logs(),
				}
				s.persistJavaExecHistory(site.ID, env, reqSummary)
				logSnippetActivity(site.ID, compileData.PrimaryClass, "allow", errCode, &store.ActivityDetails{
					Summary:   "Java snippet chunked classes_pack upload failed",
					Params:    reqSummary,
					AuthScope: authScope,
					Result:    errorResultDetails(uerr),
					HighRisk:  true,
				})
				return env, nil
			}
			extraUploadID = uid
			execArgs["extra_classes_upload_id"] = []byte(uid)
			trace.add("artifact", "info", "Uploaded compiled classes pack to host in chunks", map[string]any{
				"upload_id":   uid,
				"pack_bytes":  len(packBytes),
				"class_count": len(packedEntries),
			})
		}
	}
	if len(in.Args) > 0 {
		execArgs["snippet_args"] = []byte(strings.Join(in.Args, "\n"))
	}
	if len(in.Params) > 0 {
		pm := make(map[string]any, len(in.Params))
		for k, v := range in.Params {
			pm[k] = []byte(v)
		}
		execArgs["snippet_params"] = pm
	}

	trace.add("artifact", "info", "Prepared compiled classes for in-memory execution", map[string]any{
		"layer_id":      assets.PluginIDJavaCodeExecSnippetRunner,
		"artifact_id":   compileData.ArtifactID,
		"primary_class": compileData.PrimaryClass,
		"class_count":   len(compiledClasses),
		"total_bytes":   compileData.TotalBytes,
	})
	trace.add("dispatch", "info", "Executing compiled snippet on daemon worker thread", map[string]any{
		"main_class":  compileData.PrimaryClass,
		"method":      reqMethod,
		"parent_kind": parent.Kind,
		"timeout_ms":  timeoutMS,
	})

	started := time.Now()
	resp, err := s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, assets.PluginIDJavaCodeExecSnippetRunner, javaexec.SnippetPluginVer, execArgs, timeoutMS+4000)
	execMS := time.Since(started).Milliseconds()
	if err != nil {
		if extraUploadID != "" {
			s.abortHostUpload(reqCtx, site, keys, pc, extraUploadID)
		}
		trace.add("error", "error", "Snippet runner RPC failed", map[string]any{"error_code": errorCodeOf(err), "error_message": err.Error()})
		logSnippetActivity(site.ID, compileData.PrimaryClass, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:   "Java snippet execution failed",
			Params:    reqSummary,
			AuthScope: authScope,
			Result:    errorResultDetails(err),
			HighRisk:  true,
		})
		return nil, err
	}

	m := ntlvStringMap(resp.Data)
	classMajor, _ := strconv.Atoi(m["class_major"])
	targetMajor, _ := strconv.Atoi(m["target_class_major"])
	resultTotalBytes, _ := strconv.Atoi(m["result_total_bytes"])
	remoteDurMS, _ := strconv.ParseInt(m["duration_ms"], 10, 64)
	if remoteDurMS <= 0 {
		remoteDurMS = max(resp.DurationMS, execMS)
	}
	runData := JavaSnippetRunData{
		Compile:            *compileData,
		ClassName:          firstNonEmpty(m["class_name"], compileData.PrimaryClass),
		Method:             m["method"],
		MethodSignature:    m["method_signature"],
		ParentKind:         firstNonEmpty(m["parent_kind"], parent.Kind),
		ObjectHandleStatus: m["object_handle_status"],
		ClassMajor:         classMajor,
		TargetClassMajor:   targetMajor,
		TimedOut:           m["timed_out"] == "1",
		Result:             m["result"],
		BufferedOutput:     m["buffered_output"],
		Stdout:             m["stdout"],
		Stderr:             m["stderr"],
		StdoutTruncated:    m["stdout_truncated"] == "1",
		StderrTruncated:    m["stderr_truncated"] == "1",
		ResultType:         m["result_type"],
		ResultTotalBytes:   resultTotalBytes,
		Truncated:          m["truncated"] == "1",
		ExceptionClass:     m["exception_class"],
		ExceptionMessage:   m["exception_message"],
		StackTrace:         m["stack_trace"],
		StackTruncated:     m["stack_truncated"] == "1",
		ExecMS:             remoteDurMS,
	}

	status := "ok"
	var errCode, errMsg string
	if !resp.OK || m["ok"] == "0" {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, m["error_code"], "invocation_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, m["error_message"])
		if errCode == "path_not_allowed" {
			pErr := &javaexec.Error{Code: "path_not_allowed", Message: firstNonEmpty(errMsg, "path outside allowed_roots")}
			logSnippetActivity(site.ID, runData.ClassName, "deny", "path_not_allowed", &store.ActivityDetails{
				Summary:    "Java snippet execution denied outside allowed_roots",
				TargetPath: runData.ClassName,
				Params:     reqSummary,
				AuthScope:  authScope,
				Result:     errorResultDetails(pErr),
				HighRisk:   true,
			})
			return nil, pErr
		}
		trace.add("response", "error", "Snippet execution returned error", map[string]any{
			"error_code":      errCode,
			"error_message":   errMsg,
			"exception_class": runData.ExceptionClass,
			"timed_out":       runData.TimedOut,
			"exec_ms":         remoteDurMS,
		})
	} else {
		trace.add("response", "success", "Snippet executed on target JVM", map[string]any{
			"result_type": runData.ResultType,
			"truncated":   runData.Truncated,
			"exec_ms":     remoteDurMS,
		})
		trace.add("complete", "success", "Completed java.snippet run", nil)
	}

	env := &JavaExecEnvelope{
		Panel:         javaexec.PanelSnippet,
		Action:        "run",
		Source:        source,
		PluginID:      javaexec.SnippetPluginID,
		LayerID:       assets.PluginIDJavaCodeExecSnippetRunner,
		PluginVer:     javaexec.SnippetPluginVer,
		RunID:         trace.runID,
		HostID:        m["host_id"],
		Status:        status,
		TargetSummary: runData.ClassName,
		CacheHit:      m["layer_cache_hit"] == "1" || resp.CacheHit,
		DurationMS:    compileData.CompileMS + remoteDurMS,
		Truncated:     runData.Truncated || runData.StackTruncated || runData.StdoutTruncated || runData.StderrTruncated,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          runData,
		Logs:          trace.logs(),
	}
	s.persistJavaExecHistory(site.ID, env, reqSummary)
	logSnippetActivity(site.ID, runData.ClassName, "allow", firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Ran Java snippet " + runData.ClassName,
		Params:    reqSummary,
		AuthScope: authScope,
		Result: map[string]any{
			"status":          status,
			"artifact_id":     compileData.ArtifactID,
			"class_count":     compileData.ClassCount,
			"timed_out":       runData.TimedOut,
			"exception_class": runData.ExceptionClass,
			"error_code":      errCode,
			"duration_ms":     env.DurationMS,
		},
		HighRisk: true,
	})
	return env, nil
}

// ==================== Small helpers ====================

func ntlvStringMap(raw map[string]any) map[string]string {
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		out[k] = ntlv.ScalarString(v)
	}
	return out
}

func formatBytecodeTarget(className, method string) string {
	if className == "" {
		return method
	}
	return className + "#" + method
}

func boolFlag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func firstPositiveInt(a, b int) int {
	if a > 0 {
		return a
	}
	return b
}
