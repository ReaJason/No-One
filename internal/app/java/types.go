package java

import (
	"encoding/json"
	"sync"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/envelope"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/store"
)

const (
	javaExecArtifactTTL         = 1 * time.Hour
	maxJavaExecArtifactsPerSite = 16
	maxPendingJarUploadsPerSite = 4
	pendingJarUploadTTL         = 10 * time.Minute
)

// CachedJarNode holds cached metadata for one loaded JAR handle.
type CachedJarNode struct {
	DiskPath     string
	ParentJarIDs []string
	HasMeta      bool
}

// Host defines the narrow control-plane dependencies required by the Java execution domain.
type Host interface {
	hostdeps.CoreHost
	hostdeps.ActivityHost
	hostdeps.SessionHost

	ResolveCodeExecLayerOverride(layerID string) ([]byte, bool, error)
	ResolveJavaInspectorLayerPayload(site *store.Site, keys envelope.DerivedKeys, layerID string) ([]byte, string, error)
	GetCachedJavaPayload(siteID, endpoint, keyHash, layerID, variantID string) ([]byte, bool)
	SetCachedJavaPayload(site *store.Site, keyHash, layerID, variantID string, payload []byte)
	UpdateCodeExecHostID(site *store.Site, keyHash, hostID string) (hostChanged bool)
	EnsureSitePluginCache(site *store.Site, keyHash string)
	IsHostLayerStaged(siteID, endpoint, keyHash, layerID, layerSHA string) bool
	IsHostLayerStagedAny(siteID, endpoint, keyHash, layerID string) bool
	RecordHostLayerStaged(site *store.Site, keyHash, layerID, layerSHA string)
	IsHostResident(siteID, endpoint, keyHash string) bool
	RememberSiteProbedJakarta(siteID string, isJakarta bool)
	CachedSiteProbedJakarta(siteID string) *bool

	LookupLoadedJarBytes(siteID, jarID string) ([]byte, string)
	LookupLoadedJarSHA(siteID, jarID string) string
	LookupCachedJarForDB(siteID, jarID string) (diskPath string, rawBytes []byte, sha string, found bool)
	SnapshotCachedJarNodes(siteID string) map[string]CachedJarNode
	LookupCachedJarNode(siteID, jarID string) CachedJarNode
	RememberLoadedJarMeta(site *store.Site, keyHash, jarID, sha, diskPath string, parentJarIDs []string)
	RememberLoadedJarBytesWithSource(site *store.Site, keyHash, jarID string, raw []byte, sha, sourcePath string, parentJarIDs []string)
	ForgetLoadedJar(siteID, jarID string)
}

type pendingJarUploadSession struct {
	mu          sync.Mutex
	buf         []byte
	totalBytes  int
	expectedSHA string
	createdAt   time.Time
	expiresAt   time.Time
	closed      bool
}

// CachedArtifact represents an in-memory compiled Java snippet artifact.
type CachedArtifact struct {
	ID               string
	SiteID           string
	CreatedAt        time.Time
	ExpiresAt        time.Time
	PrimaryClassName string
	TargetRelease    int
	Classes          []javagen.SnippetCompiledClass
}

// Service owns Java execution artifact caching, pending JAR uploads, and orchestration.
type Service struct {
	host hostdeps.CoreHost
	h    Host

	mu             sync.Mutex
	artifacts      map[string]map[string]*CachedArtifact
	pendingUploads map[string]map[string]*pendingJarUploadSession
}

// New constructs a new Java execution domain service.
func New(host Host) *Service {
	return &Service{
		host:           host,
		h:              host,
		artifacts:      make(map[string]map[string]*CachedArtifact),
		pendingUploads: make(map[string]map[string]*pendingJarUploadSession),
	}
}

// Close clears all cached Java artifacts and pending JAR upload sessions.
func (s *Service) Close() {
	s.mu.Lock()
	clear(s.artifacts)
	for _, m := range s.pendingUploads {
		for _, sess := range m {
			if sess != nil {
				sess.closed = true
			}
		}
	}
	clear(s.pendingUploads)
	s.mu.Unlock()
}

var resolveCodeExecLayerOverride func(layerID string) ([]byte, error)

// SetCodeExecLayerOverrideForTest overrides code-exec layer payload resolution during tests.
func SetCodeExecLayerOverrideForTest(fn func(layerID string) ([]byte, error)) func() {
	prev := resolveCodeExecLayerOverride
	resolveCodeExecLayerOverride = fn
	return func() { resolveCodeExecLayerOverride = prev }
}

// JavaExecEnvelope is the unified response envelope across all Java Code Execution panels.
type JavaExecEnvelope struct {
	EntryID       string                       `json:"entry_id,omitempty"`
	Panel         string                       `json:"panel"`
	Action        string                       `json:"action"`
	Source        string                       `json:"source,omitempty"`
	PluginID      string                       `json:"plugin_id"`
	LayerID       string                       `json:"layer_id,omitempty"`
	PluginVer     string                       `json:"plugin_ver"`
	RunID         string                       `json:"run_id,omitempty"`
	HostID        string                       `json:"host_id,omitempty"`
	Status        string                       `json:"status"` // ok | error
	TargetSummary string                       `json:"target_summary,omitempty"`
	CacheHit      bool                         `json:"cache_hit"`
	DurationMS    int64                        `json:"duration_ms"`
	Truncated     bool                         `json:"truncated"`
	ErrorCode     string                       `json:"error_code,omitempty"`
	ErrorMessage  string                       `json:"error_message,omitempty"`
	Data          any                          `json:"data,omitempty"`
	Logs          []hostdeps.PluginRunLogEntry `json:"logs,omitempty"`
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
	SkipActivityAudit       bool                 `json:"-"`
	HistorySource           string               `json:"-"`
	ScriptPluginID          string               `json:"-"`
	ScriptPluginName        string               `json:"-"`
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
