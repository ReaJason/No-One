package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/fsmanager"
	"noone/internal/javaexec"
	"noone/internal/javainspector"
	"noone/internal/store"
)

type inspectJavaCodeExecArgs struct {
	SiteID           string `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:read authorization)"`
	Action           string `json:"action,omitempty" jsonschema:"Action: probe (default), jar_list, jar_classes, jar_describe, or native_probe"`
	StagingPath      string `json:"staging_path,omitempty" jsonschema:"Optional target directory path to inspect for writability and Linux noexec mount flag"`
	VerifyHelper     bool   `json:"verify_helper,omitempty" jsonschema:"When action is native_probe, stage and run the platform helper probe"`
	JarID            string `json:"jar_id,omitempty" jsonschema:"JAR handle ID for jar_classes or jar_describe"`
	Offset           int    `json:"offset,omitempty" jsonschema:"Pagination offset for jar_classes"`
	Limit            int    `json:"limit,omitempty" jsonschema:"Pagination limit for jar_classes (max 500)"`
	Query            string `json:"query,omitempty" jsonschema:"Optional substring filter for jar_classes"`
	IncludeResources bool   `json:"include_resources,omitempty" jsonschema:"Include resource entries in jar_classes"`
	ClassName        string `json:"class_name,omitempty" jsonschema:"Class name for jar_describe"`
	ResourceName     string `json:"resource_name,omitempty" jsonschema:"Resource name for jar_describe"`
}

type runJavaBytecodeArgs struct {
	SiteID            string               `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	ClassBytesB64     string               `json:"class_bytes_b64,omitempty" jsonschema:"Base64-encoded JVM .class bytes (max 2 MiB; auto-chunked above 512 KiB)"`
	ClassBytesHex     string               `json:"class_bytes_hex,omitempty" jsonschema:"Hex-encoded JVM .class bytes (max 2 MiB; auto-chunked above 512 KiB)"`
	ArtifactID        string               `json:"artifact_id,omitempty" jsonschema:"Optional cached snippet artifact ID returned by run_java_snippet"`
	ArtifactClassName string               `json:"artifact_class_name,omitempty" jsonschema:"Optional class name inside artifact_id when multi-class"`
	ClassName         string               `json:"class_name,omitempty" jsonschema:"Optional fully-qualified class name; inferred from classfile when omitted"`
	Method            string               `json:"method,omitempty" jsonschema:"Method name to invoke (defaults to run)"`
	Args              string               `json:"args,omitempty" jsonschema:"Newline-separated string arguments converted to the target method parameter types"`
	Parent            *javaexec.ParentSpec `json:"parent,omitempty" jsonschema:"Structured parent ClassLoader specification (tccl, system, jdk_only, jar, jars, or loader)"`
	ParentKind        string               `json:"parent_kind,omitempty" jsonschema:"Parent ClassLoader policy: tccl (default), system, jdk_only, jar, jars, or loader"`
	ParentJarID       string               `json:"parent_jar_id,omitempty" jsonschema:"Parent JAR handle ID (or comma-separated IDs) when parent_kind is jar or jars"`
	ParentJarIDs      []string             `json:"parent_jar_ids,omitempty" jsonschema:"Parent JAR handle IDs when parent_kind is jar or jars"`
	ParentLoaderID    string               `json:"parent_loader_id,omitempty" jsonschema:"Target ClassLoader ID when parent_kind is loader"`
	TimeoutMS         uint32               `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (default 30000, max 180000)"`
}

type runJavaSnippetArgs struct {
	SiteID               string               `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	Template             string               `json:"template,omitempty" jsonschema:"Snippet mode: auto (default), body, or class"`
	Mode                 string               `json:"mode,omitempty" jsonschema:"Alias of template: auto (default), body, or class"`
	Source               string               `json:"source,omitempty" jsonschema:"Java snippet source or full compilation unit"`
	SourceName           string               `json:"source_name,omitempty" jsonschema:"Optional .java filename hint for class mode"`
	ClassName            string               `json:"class_name,omitempty" jsonschema:"Optional primary FQCN hint for class mode"`
	Imports              []string             `json:"imports,omitempty" jsonschema:"Optional Java import lines for body mode"`
	Body                 string               `json:"body,omitempty" jsonschema:"Java method body returning a String or printing via out/println in body mode"`
	Method               string               `json:"method,omitempty" jsonschema:"Optional entry method name to invoke (defaults to auto detection)"`
	Args                 []string             `json:"args,omitempty" jsonschema:"Optional String[] args injected into static args field"`
	Params               map[string]string    `json:"params,omitempty" jsonschema:"Optional Map<String,String> params injected into static params field"`
	Parent               *javaexec.ParentSpec `json:"parent,omitempty" jsonschema:"Structured parent ClassLoader specification (tccl, system, jdk_only, jar, jars, loader, or object)"`
	ParentKind           string               `json:"parent_kind,omitempty" jsonschema:"Parent ClassLoader policy: tccl (default), system, jdk_only, jar, jars, loader, or object"`
	ParentJarID          string               `json:"parent_jar_id,omitempty" jsonschema:"Parent JAR handle ID (or comma-separated IDs) when parent_kind is jar or jars"`
	ParentJarIDs         []string             `json:"parent_jar_ids,omitempty" jsonschema:"Parent JAR handle IDs when parent_kind is jar or jars"`
	ParentLoaderID       string               `json:"parent_loader_id,omitempty" jsonschema:"Target ClassLoader ID when parent_kind is loader"`
	ObjectHandle         string               `json:"object_handle,omitempty" jsonschema:"Optional WeakReference object handle (obj_<id>) issued by search_java_objects"`
	ClasspathJarB64      string               `json:"classpath_jar_b64,omitempty" jsonschema:"Optional base64-encoded compile-time classpath JAR"`
	TargetRelease        int                  `json:"target_release,omitempty" jsonschema:"Optional bytecode target release (5, 6, 7, 8, 11, 17, 21); auto-aligned to target JVM when omitted"`
	AllowDefaultToString *bool                `json:"allow_default_to_string,omitempty" jsonschema:"Allow class mode snippets that do not override Object.toString()"`
	AutoStub             *bool                `json:"auto_stub,omitempty" jsonschema:"Automatically fetch missing remote class signatures and synthesize ECJ stub JARs (default true)"`
	CompileOnly          bool                 `json:"compile_only,omitempty" jsonschema:"When true, compile locally with ECJ and cache the artifact without executing on the target"`
	TimeoutMS            uint32               `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (default 10000, max 60000)"`
}

type listJavaScriptPluginsArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:read authorization)"`
	Query  string `json:"query,omitempty" jsonschema:"Optional substring filter across plugin ID, name, and description"`
}

type runJavaScriptPluginArgs struct {
	SiteID         string               `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	PluginID       string               `json:"plugin_id" jsonschema:"Saved SQLite Java scripted plugin ID"`
	Params         map[string]string    `json:"params,omitempty" jsonschema:"Optional parameter values validated against plugin args_schema"`
	Args           []string             `json:"args,omitempty" jsonschema:"Optional String[] arguments passed to snippet static args field"`
	Method         string               `json:"method,omitempty" jsonschema:"Optional entry method override"`
	Parent         *javaexec.ParentSpec `json:"parent,omitempty" jsonschema:"Optional parent ClassLoader override"`
	ParentKind     string               `json:"parent_kind,omitempty" jsonschema:"Optional flat parent ClassLoader kind override"`
	ParentJarID    string               `json:"parent_jar_id,omitempty" jsonschema:"Optional parent JAR handle ID override"`
	ParentJarIDs   []string             `json:"parent_jar_ids,omitempty" jsonschema:"Optional parent JAR handle IDs override"`
	ParentLoaderID string               `json:"parent_loader_id,omitempty" jsonschema:"Optional parent ClassLoader ID override"`
	TargetRelease  int                  `json:"target_release,omitempty" jsonschema:"Optional bytecode target release override"`
	ObjectHandle   string               `json:"object_handle,omitempty" jsonschema:"Optional WeakReference object handle (obj_<id>) bound to static target"`
	TimeoutMS      uint32               `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds"`
}

func mergeMCPParentSpec(nested *javaexec.ParentSpec, kind, jarID string, jarIDs []string, loaderID string) *javaexec.ParentSpec {
	var spec javaexec.ParentSpec
	hasAny := false
	if nested != nil {
		spec = *nested
		if len(nested.JarIDs) > 0 {
			spec.JarIDs = append([]string(nil), nested.JarIDs...)
		}
		hasAny = true
	}
	if strings.TrimSpace(kind) != "" {
		spec.Kind = strings.TrimSpace(kind)
		hasAny = true
	}
	if strings.TrimSpace(jarID) != "" {
		spec.JarID = strings.TrimSpace(jarID)
		hasAny = true
	}
	if len(jarIDs) > 0 {
		spec.JarIDs = append(spec.JarIDs, jarIDs...)
		hasAny = true
	}
	if strings.TrimSpace(loaderID) != "" {
		spec.LoaderID = strings.TrimSpace(loaderID)
		hasAny = true
	}
	if !hasAny {
		return nil
	}
	if strings.TrimSpace(spec.Kind) == "" {
		switch {
		case strings.TrimSpace(spec.LoaderID) != "":
			spec.Kind = "loader"
		case len(spec.JarIDs) > 1:
			spec.Kind = "jars"
		case len(spec.JarIDs) == 1 || strings.TrimSpace(spec.JarID) != "":
			spec.Kind = "jar"
		}
	}
	return &spec
}

type manageJavaJNAToolArgs struct {
	SiteID      string         `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	Action      string         `json:"action" jsonschema:"Action: status, install, uninstall, bridge_has, bridge_describe, bridge_acquire, bridge_invoke, bridge_release, or bridge_status"`
	StagingPath string         `json:"staging_path,omitempty" jsonschema:"Optional writable non-noexec target directory for jnidispatch extraction"`
	Force       bool           `json:"force,omitempty" jsonschema:"Force uninstall even if consumer leases are active"`
	ToolID      string         `json:"tool_id,omitempty" jsonschema:"Tool provider ID (default jna)"`
	ConsumerID  string         `json:"consumer_id,omitempty" jsonschema:"Consumer plugin ID for bridge_acquire"`
	LeaseID     string         `json:"lease_id,omitempty" jsonschema:"Lease ID for bridge_invoke / bridge_release"`
	ToolAction  string         `json:"tool_action,omitempty" jsonschema:"Sub-action for bridge_invoke"`
	CallArgs    map[string]any `json:"call_args,omitempty" jsonschema:"Sub-arguments for bridge_invoke"`
}

type invokeJavaNativeArgs struct {
	SiteID           string               `json:"site_id" jsonschema:"Target Java site ID (requires native:execute authorization)"`
	Action           string               `json:"action" jsonschema:"Action: call_once, load_library, get_function, invoke, alloc, alloc_string, read_memory, write_memory, read_string, write_string, free, release_library, or list_handles"`
	Library          string               `json:"library,omitempty" jsonschema:"Library name (e.g. c, libc, kernel32, msvcrt, process) or absolute path"`
	LibID            string               `json:"lib_id,omitempty" jsonschema:"Loaded library handle ID"`
	Symbol           string               `json:"symbol,omitempty" jsonschema:"Exported C symbol name"`
	CallFlags        int                  `json:"call_flags,omitempty" jsonschema:"Optional JNA call flags"`
	FnID             string               `json:"fn_id,omitempty" jsonschema:"Resolved function handle ID"`
	ReturnType       string               `json:"return_type,omitempty" jsonschema:"void, int8, uint8, int16, uint16, int32, uint32, int64, uint64, float, double, bool, string, wide_string, bytes, or pointer"`
	ReturnLength     int                  `json:"return_length,omitempty" jsonschema:"Byte length when return_type is bytes"`
	Args             []app.JavaJNAArgSpec `json:"args,omitempty" jsonschema:"Typed native call arguments (supports out_buffer and out_string with size for call_once)"`
	CaptureLastError bool                 `json:"capture_last_error,omitempty" jsonschema:"Capture Native.getLastError() after invoke"`
	AutoInstall      *bool                `json:"auto_install,omitempty" jsonschema:"Auto-install JNA runtime on demand during call_once (default true)"`
	StagingPath      string               `json:"staging_path,omitempty" jsonschema:"Optional staging directory for JNA auto_install in call_once (checked against allowed_roots)"`
	Size             int64                `json:"size,omitempty" jsonschema:"Allocation size in bytes (max 16 MiB single / 64 MiB host)"`
	Wide             bool                 `json:"wide,omitempty" jsonschema:"Use wide UTF-16 string encoding"`
	Value            string               `json:"value,omitempty" jsonschema:"String value for alloc_string / write_string"`
	HandleID         string               `json:"handle_id,omitempty" jsonschema:"Memory or string handle ID"`
	MemID            string               `json:"mem_id,omitempty" jsonschema:"Memory handle ID"`
	StrID            string               `json:"str_id,omitempty" jsonschema:"String handle ID"`
	Address          string               `json:"address,omitempty" jsonschema:"Raw hex pointer address"`
	Offset           int64                `json:"offset,omitempty" jsonschema:"Byte offset within buffer"`
	Length           int                  `json:"length,omitempty" jsonschema:"Byte length for read_memory"`
	DataB64          string               `json:"data_b64,omitempty" jsonschema:"Base64 bytes for write_memory"`
	Hex              string               `json:"hex,omitempty" jsonschema:"Hex bytes for write_memory"`
}

type loadJavaJARArgs struct {
	SiteID         string               `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	Action         string               `json:"action,omitempty" jsonschema:"load_disk, load_memory, assemble_begin, assemble_append, assemble_commit, or assemble_abort"`
	Path           string               `json:"path,omitempty" jsonschema:"Target filesystem JAR path for load_disk (checked against allowed_roots)"`
	JarBytesB64    string               `json:"jar_bytes_b64,omitempty" jsonschema:"Base64-encoded JAR bytes for load_memory (auto-chunked > 256 KiB, max 16 MiB)"`
	ArtifactID     string               `json:"artifact_id,omitempty" jsonschema:"Cached multi-class snippet artifact ID to load as memory JAR"`
	Label          string               `json:"label,omitempty" jsonschema:"Optional display label for the JAR handle"`
	Parent         *javaexec.ParentSpec `json:"parent,omitempty" jsonschema:"Structured parent ClassLoader specification (jdk_only, target_tccl, target_system, jar, jars, or loader)"`
	ParentKind     string               `json:"parent_kind,omitempty" jsonschema:"Parent ClassLoader: jdk_only (default), target_tccl, tccl, target_system, system, jar, jars, or loader"`
	ParentJarID    string               `json:"parent_jar_id,omitempty" jsonschema:"Parent JAR handle ID (or comma-separated IDs) when parent_kind is jar or jars"`
	ParentJarIDs   []string             `json:"parent_jar_ids,omitempty" jsonschema:"Parent JAR handle IDs when parent_kind is jar or jars"`
	ParentLoaderID string               `json:"parent_loader_id,omitempty" jsonschema:"Target ClassLoader ID when parent_kind is loader"`
	UploadID       string               `json:"upload_id,omitempty" jsonschema:"Upload session ID for chunked assembly"`
	TotalBytes     int                  `json:"total_bytes,omitempty" jsonschema:"Total byte count for assemble_begin"`
	SHA256         string               `json:"sha256,omitempty" jsonschema:"Optional expected SHA-256 hex digest"`
	ChunkB64       string               `json:"chunk_b64,omitempty" jsonschema:"Base64 chunk bytes for assemble_append"`
	TimeoutMS      uint32               `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds"`
}

type invokeJavaJARArgs struct {
	SiteID     string   `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	Action     string   `json:"action,omitempty" jsonschema:"invoke (default) or run_main"`
	JarID      string   `json:"jar_id" jsonschema:"Loaded JAR handle ID"`
	ClassName  string   `json:"class_name,omitempty" jsonschema:"Target class FQCN (defaults to manifest Main-Class for run_main)"`
	Method     string   `json:"method,omitempty" jsonschema:"Method name for invoke"`
	Args       string   `json:"args,omitempty" jsonschema:"Newline-separated string arguments"`
	InvokeArgs []string `json:"invoke_args,omitempty" jsonschema:"Explicit array of string arguments"`
	TimeoutMS  uint32   `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (default 10000, max 60000)"`
}

type unloadJavaJARArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	JarID  string `json:"jar_id" jsonschema:"Loaded JAR handle ID to unload"`
	Force  bool   `json:"force,omitempty" jsonschema:"Force unload even if child JARs depend on it"`
}

type executeNativeShellcodeArgs struct {
	SiteID           string `json:"site_id" jsonschema:"Target Java site ID (requires native:execute authorization)"`
	PayloadB64       string `json:"payload_b64,omitempty" jsonschema:"Base64 shellcode bytes (max 256 KiB inline)"`
	PayloadHex       string `json:"payload_hex,omitempty" jsonschema:"Hex shellcode bytes (max 256 KiB inline)"`
	PayloadPath      string `json:"payload_path,omitempty" jsonschema:"Target filesystem shellcode path (max 16 MiB, checked against allowed_roots)"`
	DeclaredOS       string `json:"declared_os" jsonschema:"Declared payload OS: linux, darwin, or windows"`
	DeclaredArch     string `json:"declared_arch" jsonschema:"Declared payload arch: x86_64, aarch64, or x86"`
	DeclaredBits     string `json:"declared_bits" jsonschema:"Declared payload bitness: 64 or 32"`
	EntryOffset      int    `json:"entry_offset,omitempty" jsonschema:"Entry offset within payload"`
	ArgText          string `json:"arg_text,omitempty" jsonschema:"Optional argument text passed to shellcode"`
	ExecutionMode    string `json:"execution_mode,omitempty" jsonschema:"helper (isolated process, default) or in_process (JNA inside target JVM)"`
	ConfirmInProcess bool   `json:"confirm_in_process,omitempty" jsonschema:"Required explicit confirmation when execution_mode is in_process"`
	StagingPath      string `json:"staging_path,omitempty" jsonschema:"Optional writable non-noexec staging directory (checked against allowed_roots)"`
	TimeoutMS        uint32 `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds (default 10000, max 60000)"`
}

type executeNativePEArgs struct {
	SiteID      string `json:"site_id" jsonschema:"Target Java site ID (requires native:execute authorization)"`
	PayloadB64  string `json:"payload_b64,omitempty" jsonschema:"Base64 Windows PE (.exe/.dll) bytes (max 256 KiB inline)"`
	PayloadHex  string `json:"payload_hex,omitempty" jsonschema:"Hex Windows PE bytes (max 256 KiB inline)"`
	PayloadPath string `json:"payload_path,omitempty" jsonschema:"Target filesystem PE path (max 16 MiB, checked against allowed_roots)"`
	ExportName  string `json:"export_name,omitempty" jsonschema:"Optional DLL export function name to invoke after DllMain"`
	StagingPath string `json:"staging_path,omitempty" jsonschema:"Optional writable non-noexec staging directory (checked against allowed_roots)"`
	TimeoutMS   uint32 `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds (default 10000, max 60000)"`
}

type javaExecNativeBOFArgs struct {
	SiteID         string            `json:"site_id" jsonschema:"Target Java site ID (requires native:execute authorization)"`
	BOFBytesB64    string            `json:"bof_bytes_b64,omitempty" jsonschema:"Base64 COFF BOF object file (.o) bytes (max 256 KiB inline)"`
	BOFBytesHex    string            `json:"bof_bytes_hex,omitempty" jsonschema:"Hex COFF BOF object bytes (max 256 KiB inline)"`
	BOFPath        string            `json:"bof_path,omitempty" jsonschema:"Target filesystem COFF BOF object path (max 16 MiB, checked against allowed_roots)"`
	BOFEntry       string            `json:"bof_entry,omitempty" jsonschema:"Optional BOF entrypoint symbol name (default go)"`
	Args           []javaexec.BOFArg `json:"args,omitempty" jsonschema:"Typed Beacon BOF arguments packed via BeaconDataPack"`
	BOFArgsB64     string            `json:"bof_args_b64,omitempty" jsonschema:"Optional pre-packed Base64 BeaconDataPack argument buffer"`
	StagingPath    string            `json:"staging_path,omitempty" jsonschema:"Optional writable non-noexec staging directory (checked against allowed_roots)"`
	MemoryLoadMode string            `json:"memory_load_mode,omitempty" jsonschema:"Optional Linux memory load mode: auto (default), memfd, or disk"`
	TimeoutMS      uint32            `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds (default 10000, max 60000)"`
}

type inspectJavaInstrumentationArgs struct {
	SiteID      string `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:read authorization)"`
	StagingPath string `json:"staging_path,omitempty" jsonschema:"Optional target staging directory path hint checked against allowed_roots"`
}

type manageJavaInstrumentationArgs struct {
	SiteID             string   `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:manage authorization)"`
	Action             string   `json:"action" jsonschema:"Instrumentation action: bootstrap, jpms_open, hotswap (or redefine), transformers_list, or transformers_remove"`
	Channel            string   `json:"channel,omitempty" jsonschema:"Bootstrap channel: auto (default), attach, or jvmti_jna"`
	StagingPath        string   `json:"staging_path,omitempty" jsonschema:"Optional staging directory path for bootstrap Agent JAR (checked against allowed_roots)"`
	Module             string   `json:"module,omitempty" jsonschema:"Target JPMS module name for jpms_open (e.g. java.base)"`
	Package            string   `json:"package,omitempty" jsonschema:"Target JPMS package name for jpms_open (e.g. java.lang)"`
	Packages           []string `json:"packages,omitempty" jsonschema:"Optional list of JPMS packages to open for jpms_open"`
	TargetClass        string   `json:"target_class,omitempty" jsonschema:"Optional target class FQCN whose module is opened in jpms_open"`
	ClassName          string   `json:"class_name,omitempty" jsonschema:"Target class FQCN for hotswap or transformer class name for transformers_remove"`
	Name               string   `json:"name,omitempty" jsonschema:"Optional transformer component name for transformers_remove"`
	LoaderID           string   `json:"loader_id,omitempty" jsonschema:"Optional ClassLoader ID disambiguator for hotswap"`
	ClassBytesB64      string   `json:"class_bytes_b64,omitempty" jsonschema:"Base64-encoded replacement .class bytes for hotswap"`
	ClassBytesHex      string   `json:"class_bytes_hex,omitempty" jsonschema:"Hex-encoded replacement .class bytes for hotswap"`
	ArtifactID         string   `json:"artifact_id,omitempty" jsonschema:"Cached snippet artifact ID containing compiled replacement .class bytes for hotswap"`
	TransformerHash    string   `json:"transformer_hash,omitempty" jsonschema:"Optional identity hash of the ClassFileTransformer to remove"`
	RetransformClasses []string `json:"retransform_classes,omitempty" jsonschema:"Optional class FQCNs to retransform after removing a ClassFileTransformer"`
	Force              bool     `json:"force,omitempty" jsonschema:"Force transformer removal when applicable"`
	TimeoutMS          uint32   `json:"timeout_ms,omitempty" jsonschema:"Execution timeout in milliseconds (default 30000, max 180000)"`
}

type harvestJavaSecretsArgs struct {
	SiteID     string   `json:"site_id" jsonschema:"Target Java site ID (requires codeexec:read authorization)"`
	Categories []string `json:"categories,omitempty" jsonschema:"Optional categories to scan: env, config_center, jwt, session, cloud_aksk, redis (defaults to all)"`
	MaxItems   int      `json:"max_items,omitempty" jsonschema:"Maximum secret items to return (default 500, max 2000)"`
	Filter     string   `json:"filter,omitempty" jsonschema:"Optional case-insensitive substring filter across secret keys, values, and sources"`
	TimeoutMS  uint32   `json:"timeout_ms,omitempty" jsonschema:"Scan timeout in milliseconds (default 25000, max 180000)"`
}

type javaRedisExecArgs struct {
	SiteID        string   `json:"site_id" jsonschema:"Target Java site ID"`
	RedisHandleID string   `json:"redis_handle_id,omitempty" jsonschema:"Optional live Redis handle ID discovered by harvest_java_secrets for credential-free reuse"`
	Host          string   `json:"host,omitempty" jsonschema:"Redis host when redis_handle_id is omitted (default 127.0.0.1)"`
	Port          int      `json:"port,omitempty" jsonschema:"Redis port when redis_handle_id is omitted (default 6379)"`
	Username      string   `json:"username,omitempty" jsonschema:"Optional Redis ACL username for direct RESP2 socket connection"`
	Password      string   `json:"password,omitempty" jsonschema:"Optional Redis password for direct RESP2 socket connection"`
	Database      int      `json:"database,omitempty" jsonschema:"Redis logical database index (default 0)"`
	SSL           bool     `json:"ssl,omitempty" jsonschema:"Use TLS/SSL for direct RESP2 socket connection"`
	Command       string   `json:"command" jsonschema:"Redis command name or command line (read-only allowlist enforced by inspect_java_redis)"`
	Args          []string `json:"args,omitempty" jsonschema:"Optional explicit Redis command arguments"`
	TimeoutMS     uint32   `json:"timeout_ms,omitempty" jsonschema:"Command timeout in milliseconds (default 5000, max 30000)"`
}

var allowedJNABridgeToolActions = map[string]bool{
	"status":          true,
	"list_handles":    true,
	"load_library":    true,
	"get_function":    true,
	"invoke":          true,
	"alloc":           true,
	"alloc_string":    true,
	"read_memory":     true,
	"write_memory":    true,
	"read_string":     true,
	"write_string":    true,
	"free":            true,
	"release_library": true,
}

func checkJavaExecMCPAllowedRoots(candidate string, allowedRoots []string) error {
	if len(allowedRoots) == 0 {
		return nil
	}
	if err := javaexec.CheckAllowedRoots(candidate, allowedRoots); err != nil {
		return err
	}
	hasUNCRoot := slices.ContainsFunc(allowedRoots, func(r string) bool {
		trimmed := strings.TrimSpace(r)
		return strings.HasPrefix(trimmed, `\\`)
	})
	if !hasUNCRoot {
		if err := fsmanager.CheckAllowedRoots(candidate, allowedRoots); err != nil {
			return &javaexec.Error{Code: "path_not_allowed", Message: "path outside allowed_roots: " + err.Error()}
		}
	}
	return nil
}

func (s *Server) authorizeJavaJNABridgeInvoke(ctx context.Context, actor app.Actor, siteID, toolAct string) *mcp.CallToolResult {
	if _, denied := s.authorizePluginTool(ctx, actor, "manage_java_jna_tool", siteID, toolAct, app.ScopeNativeExecute); denied != nil {
		return denied
	}
	return nil
}

func (s *Server) javaCodeExecTools() []ToolSpec {
	var specs []ToolSpec
	specs = append(specs, s.javaBytecodeAndSnippetTools()...)
	specs = append(specs, s.javaJARAndJNATools()...)
	specs = append(specs, s.javaInstrumentAndSecretsTools()...)
	return specs
}

func (s *Server) javaBytecodeAndSnippetTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"inspect_java_code_exec",
			"Probe a Java target JVM for code execution metadata, inspect loaded JAR handles/classes/resources, or probe the isolated native helper. Requires codeexec:read authorization.",
			"java_code_exec",
			app.ScopeCodeExecRead,
			[]string{"java.code_exec.probe", "mcp.inspect_java_code_exec"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectJavaCodeExecArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				staging := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "inspect_java_code_exec", args.SiteID, staging, app.ScopeCodeExecRead)
				if denied != nil {
					return denied, nil, nil
				}
				if staging != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(staging, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.inspect_java_code_exec", args.SiteID, staging, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP staging_path denied outside allowed_roots",
							TargetPath: staging,
							Params:     map[string]any{"staging_path": staging},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecRead, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
						})
						return errToolResult(err), nil, nil
					}
				}
				act := strings.ToLower(strings.TrimSpace(args.Action))
				var resp any
				var err error
				switch act {
				case "jar_list", "list_jars":
					resp, err = s.app.InspectJavaJAR(ctx, actor, args.SiteID, app.JavaJARInspectInput{Action: "list_jars"})
				case "jar_classes", "list_classes":
					resp, err = s.app.InspectJavaJAR(ctx, actor, args.SiteID, app.JavaJARInspectInput{
						Action: "list_classes", JarID: args.JarID, Offset: args.Offset, Limit: args.Limit, Query: args.Query, IncludeResources: args.IncludeResources,
					})
				case "jar_describe", "describe":
					resp, err = s.app.InspectJavaJAR(ctx, actor, args.SiteID, app.JavaJARInspectInput{
						Action: "describe", JarID: args.JarID, ClassName: args.ClassName, ResourceName: args.ResourceName,
					})
				case "native_probe":
					resp, err = s.app.ProbeNativeLoader(ctx, actor, args.SiteID, app.JavaNativeProbeInput{StagingPath: staging, VerifyHelper: args.VerifyHelper})
				default:
					resp, err = s.app.ProbeJavaCodeExec(ctx, actor, args.SiteID, staging)
				}
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"run_java_bytecode",
			"Load JVM .class bytecode purely in memory (java.bytecode v1.1.0, up to 2 MiB with automatic chunked assembly above 512 KiB) and invoke a method on a Java target with selectable parent ClassLoader and structured exception stack traces. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.bytecode", "mcp.run_java_bytecode"},
			func(ctx context.Context, req *mcp.CallToolRequest, args runJavaBytecodeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				target := strings.TrimSpace(args.ClassName)
				if target == "" {
					target = strings.TrimSpace(args.ArtifactID)
				}
				if _, denied := s.authorizePluginTool(ctx, actor, "run_java_bytecode", args.SiteID, target, app.ScopeCodeExecManage); denied != nil {
					return denied, nil, nil
				}
				parent := mergeMCPParentSpec(args.Parent, args.ParentKind, args.ParentJarID, args.ParentJarIDs, args.ParentLoaderID)
				resp, err := s.app.RunJavaBytecode(ctx, actor, args.SiteID, app.JavaBytecodeRunInput{
					ClassBytesB64:     args.ClassBytesB64,
					ClassBytesHex:     args.ClassBytesHex,
					ArtifactID:        args.ArtifactID,
					ArtifactClassName: args.ArtifactClassName,
					ClassName:         args.ClassName,
					Method:            args.Method,
					Args:              args.Args,
					Parent:            parent,
					TimeoutMS:         args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"run_java_snippet",
			"Compile Java source locally via Eclipse ECJ (auto-aligning bytecode target_release to the target JVM) and optionally run an entry method (auto-detected or specified via method) on a daemon worker thread in memory on a Java target (java.snippet v1.0.0). Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.snippet.run", "mcp.run_java_snippet"},
			func(ctx context.Context, req *mcp.CallToolRequest, args runJavaSnippetArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "run_java_snippet", args.SiteID, strings.TrimSpace(args.ClassName), app.ScopeCodeExecManage); denied != nil {
					return denied, nil, nil
				}
				parent := mergeMCPParentSpec(args.Parent, args.ParentKind, args.ParentJarID, args.ParentJarIDs, args.ParentLoaderID)
				if args.CompileOnly {
					resp, err := s.app.CompileJavaSnippet(ctx, actor, args.SiteID, app.JavaSnippetCompileInput{
						Template:        args.Template,
						Mode:            args.Mode,
						Source:          args.Source,
						SourceName:      args.SourceName,
						ClassName:       args.ClassName,
						Imports:         args.Imports,
						Body:            args.Body,
						TargetRelease:   args.TargetRelease,
						ClasspathJarB64: args.ClasspathJarB64,
						Parent:          parent,
						AutoStub:        args.AutoStub,
					})
					if err != nil {
						if errors.Is(err, store.ErrNotFound) {
							return errToolResult(app.ErrAccessDenied), nil, nil
						}
						return errToolResult(err), nil, nil
					}
					return okToolResult(resp)
				}
				runInput := app.JavaSnippetRunInput{
					Template:        args.Template,
					Mode:            args.Mode,
					Source:          args.Source,
					SourceName:      args.SourceName,
					ClassName:       args.ClassName,
					Imports:         args.Imports,
					Body:            args.Body,
					Method:          args.Method,
					Args:            args.Args,
					Params:          args.Params,
					Parent:          parent,
					TargetRelease:   args.TargetRelease,
					ClasspathJarB64: args.ClasspathJarB64,
					ObjectHandle:    args.ObjectHandle,
					AutoStub:        args.AutoStub,
					TimeoutMS:       args.TimeoutMS,
				}
				if args.AllowDefaultToString != nil {
					if *args.AllowDefaultToString {
						runInput.AllowDefaultToString = true
					} else {
						runInput.DisallowDefaultToString = true
					}
				}
				resp, err := s.app.RunJavaSnippet(ctx, actor, args.SiteID, runInput)
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"list_java_script_plugins",
			"List saved SQLite Java scripted plugins with their argument schemas, parent ClassLoader specs, and target Java release. Requires codeexec:read authorization on a Java site.",
			"java_code_exec",
			app.ScopeCodeExecRead,
			[]string{"mcp.list_java_script_plugins"},
			func(ctx context.Context, req *mcp.CallToolRequest, args listJavaScriptPluginsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "list_java_script_plugins", args.SiteID, strings.TrimSpace(args.Query), app.ScopeCodeExecRead); denied != nil {
					return denied, nil, nil
				}
				site, err := s.app.GetSite(ctx, args.SiteID)
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				if site.Runtime != "java" {
					return errToolResult(&javaexec.Error{
						Code:    "unsupported_runtime",
						Message: fmt.Sprintf("site %s runtime %q does not support Java scripted plugins", site.ID, site.Runtime),
					}), nil, nil
				}
				items, err := s.app.ListJavaScriptedPlugins(ctx, args.Query)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(map[string]any{"plugins": items})
			},
		),
		newToolSpec(
			"run_java_script_plugin",
			"Execute a saved SQLite Java scripted plugin on a Java target site with schema-validated parameters, persisted parent ClassLoader binding, and optional WeakReference object handle injection. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.script_plugin.run", "mcp.run_java_script_plugin"},
			func(ctx context.Context, req *mcp.CallToolRequest, args runJavaScriptPluginArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "run_java_script_plugin", args.SiteID, strings.TrimSpace(args.PluginID), app.ScopeCodeExecManage); denied != nil {
					return denied, nil, nil
				}
				parent := mergeMCPParentSpec(args.Parent, args.ParentKind, args.ParentJarID, args.ParentJarIDs, args.ParentLoaderID)
				resp, err := s.app.RunJavaScriptedPlugin(ctx, actor, args.SiteID, args.PluginID, app.JavaScriptedPluginRunInput{
					Params:        args.Params,
					Args:          args.Args,
					Method:        args.Method,
					Parent:        parent,
					TargetRelease: args.TargetRelease,
					ObjectHandle:  args.ObjectHandle,
					TimeoutMS:     args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
	}
}

func (s *Server) javaJARAndJNATools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"manage_java_jna_tool",
			"Install, inspect, or uninstall the slimmed JNA 5.13.0 runtime provider (java.jna v1.0.0) and manage cross-plugin tools bridge leases. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.jna_runtime", "mcp.manage_java_jna_tool"},
			func(ctx context.Context, req *mcp.CallToolRequest, args manageJavaJNAToolArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				staging := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "manage_java_jna_tool", args.SiteID, staging, app.ScopeCodeExecManage)
				if denied != nil {
					return denied, nil, nil
				}
				if staging != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(staging, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.manage_java_jna_tool", args.SiteID, staging, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP JNA staging_path denied outside allowed_roots",
							TargetPath: staging,
							Params:     map[string]any{"staging_path": staging},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecManage, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(err), nil, nil
					}
				}
				if strings.EqualFold(strings.TrimSpace(args.Action), "bridge_invoke") {
					toolAct := strings.ToLower(strings.TrimSpace(args.ToolAction))
					if !allowedJNABridgeToolActions[toolAct] {
						return errToolResult(&javaexec.Error{
							Code:    "invalid_input",
							Message: fmt.Sprintf("unsupported or restricted bridge_invoke tool_action %q", args.ToolAction),
						}), nil, nil
					}
					if toolAct != "status" && toolAct != "list_handles" {
						if denied := s.authorizeJavaJNABridgeInvoke(ctx, actor, args.SiteID, toolAct); denied != nil {
							return denied, nil, nil
						}
					}
					if args.CallArgs != nil {
						for _, key := range []string{"library", "name", "staging_dir", "path"} {
							raw, ok := args.CallArgs[key]
							if !ok || raw == nil {
								continue
							}
							candidate, ok := raw.(string)
							if !ok {
								return errToolResult(&javaexec.Error{
									Code:    "invalid_input",
									Message: fmt.Sprintf("call_args.%s must be a string", key),
								}), nil, nil
							}
							candidate = strings.TrimSpace(candidate)
							if candidate == "" || len(allowedRoots) == 0 {
								continue
							}
							pathLike := key == "staging_dir" || key == "path" || javaexec.IsSharedLibraryOrPathLike(candidate)
							if !pathLike {
								continue
							}
							if err := checkJavaExecMCPAllowedRoots(candidate, allowedRoots); err != nil {
								reqScope := app.ScopeNativeExecute
								if toolAct == "status" || toolAct == "list_handles" {
									reqScope = app.ScopeCodeExecManage
								}
								s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.manage_java_jna_tool", args.SiteID, candidate, "path_not_allowed", &store.ActivityDetails{
									Summary:    "MCP JNA bridge_invoke " + key + " denied outside allowed_roots",
									TargetPath: candidate,
									Params:     map[string]any{key: candidate, "tool_action": toolAct},
									AuthScope:  &store.ActivityAuthScope{RequiredScope: reqScope, AllowedRoots: allowedRoots},
									Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
									HighRisk:   true,
								})
								return errToolResult(err), nil, nil
							}
						}
					}
				}
				resp, err := s.app.ManageJavaJNATool(ctx, actor, args.SiteID, app.JavaJNARuntimeInput{
					Action: args.Action, StagingPath: staging, Force: args.Force, ToolID: args.ToolID,
					ConsumerID: args.ConsumerID, LeaseID: args.LeaseID, ToolAction: args.ToolAction, CallArgs: args.CallArgs,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"invoke_java_native",
			"Load native shared libraries, resolve C symbols, invoke typed C-ABI functions, and manage native memory buffers via JNA inside the target JVM process. Requires native:execute authorization.",
			"java_code_exec",
			app.ScopeNativeExecute,
			[]string{"java.code_exec.native_library", "mcp.invoke_java_native"},
			func(ctx context.Context, req *mcp.CallToolRequest, args invokeJavaNativeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				libPath := strings.TrimSpace(args.Library)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "invoke_java_native", args.SiteID, libPath, app.ScopeNativeExecute)
				if denied != nil {
					return denied, nil, nil
				}
				if libPath != "" && len(allowedRoots) > 0 && javaexec.IsSharedLibraryOrPathLike(libPath) {
					if err := checkJavaExecMCPAllowedRoots(libPath, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.invoke_java_native", args.SiteID, libPath, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP native library path denied outside allowed_roots",
							TargetPath: libPath,
							Params:     map[string]any{"library": libPath},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeNativeExecute, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(err), nil, nil
					}
				}
				stagingPath := strings.TrimSpace(args.StagingPath)
				if stagingPath != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(stagingPath, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.invoke_java_native", args.SiteID, stagingPath, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP native staging_path denied outside allowed_roots",
							TargetPath: stagingPath,
							Params:     map[string]any{"staging_path": stagingPath},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeNativeExecute, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(err), nil, nil
					}
				}
				resp, err := s.app.InvokeJavaJNANative(ctx, actor, args.SiteID, app.JavaJNANativeInput{
					Action: args.Action, Library: args.Library, LibID: args.LibID, Symbol: args.Symbol,
					CallFlags: args.CallFlags, FnID: args.FnID, ReturnType: args.ReturnType, ReturnLength: args.ReturnLength,
					NativeArgs: args.Args, CaptureLastError: args.CaptureLastError, AutoInstall: args.AutoInstall,
					StagingPath: stagingPath, Size: args.Size, Wide: args.Wide,
					Value: args.Value, HandleID: args.HandleID, MemID: args.MemID, StrID: args.StrID, Address: args.Address,
					Offset: args.Offset, Length: args.Length, DataB64: args.DataB64, Hex: args.Hex,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"load_java_jar",
			"Load a JAR into the Java code execution host from target disk (<= 128 MiB) or in-memory bytes/chunks (<= 16 MiB) with Multi-Release and parent ClassLoader chaining. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.jar_load", "mcp.load_java_jar"},
			func(ctx context.Context, req *mcp.CallToolRequest, args loadJavaJARArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				jarPath := strings.TrimSpace(args.Path)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "load_java_jar", args.SiteID, jarPath, app.ScopeCodeExecManage)
				if denied != nil {
					return denied, nil, nil
				}
				if jarPath != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(jarPath, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.load_java_jar", args.SiteID, jarPath, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP JAR path denied outside allowed_roots",
							TargetPath: jarPath,
							Params:     map[string]any{"path": jarPath},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecManage, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(err), nil, nil
					}
				}
				parent := mergeMCPParentSpec(args.Parent, args.ParentKind, args.ParentJarID, args.ParentJarIDs, args.ParentLoaderID)
				resp, err := s.app.LoadJavaJAR(ctx, actor, args.SiteID, app.JavaJARLoadInput{
					Action: args.Action, Path: jarPath, JarBytesB64: args.JarBytesB64, ArtifactID: args.ArtifactID,
					Label: args.Label, Parent: parent, UploadID: args.UploadID, TotalBytes: args.TotalBytes,
					SHA256: args.SHA256, ChunkB64: args.ChunkB64, TimeoutMS: args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"invoke_java_jar",
			"Invoke a method or run_main() (with TCCL switch/restore) inside a loaded JAR handle on a target JVM daemon worker thread. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.jar_invoke", "mcp.invoke_java_jar"},
			func(ctx context.Context, req *mcp.CallToolRequest, args invokeJavaJARArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "invoke_java_jar", args.SiteID, args.JarID, app.ScopeCodeExecManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InvokeJavaJAR(ctx, actor, args.SiteID, app.JavaJARInvokeInput{
					Action: args.Action, JarID: args.JarID, ClassName: args.ClassName, Method: args.Method,
					Args: args.Args, InvokeArgs: args.InvokeArgs, TimeoutMS: args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"unload_java_jar",
			"Unload a mounted JAR handle and close its ClassLoader resources on the Java code execution host (preserves original disk files). Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.jar_unload", "mcp.unload_java_jar"},
			func(ctx context.Context, req *mcp.CallToolRequest, args unloadJavaJARArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "unload_java_jar", args.SiteID, args.JarID, app.ScopeCodeExecManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.UnloadJavaJAR(ctx, actor, args.SiteID, app.JavaJARUnloadInput{JarID: args.JarID, Force: args.Force})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"execute_native_shellcode",
			"Execute platform-matched shellcode via the isolated native helper process (default) or explicitly confirmed in_process JNA mode. Requires native:execute authorization.",
			"java_code_exec",
			app.ScopeNativeExecute,
			[]string{"java.code_exec.native_payload", "mcp.execute_native_shellcode"},
			func(ctx context.Context, req *mcp.CallToolRequest, args executeNativeShellcodeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				payloadPath := strings.TrimSpace(args.PayloadPath)
				stagingPath := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "execute_native_shellcode", args.SiteID, payloadPath, app.ScopeNativeExecute)
				if denied != nil {
					return denied, nil, nil
				}
				for _, p := range []struct{ key, val string }{{"payload_path", payloadPath}, {"staging_path", stagingPath}} {
					if p.val != "" && len(allowedRoots) > 0 {
						if err := checkJavaExecMCPAllowedRoots(p.val, allowedRoots); err != nil {
							s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.execute_native_shellcode", args.SiteID, p.val, "path_not_allowed", &store.ActivityDetails{
								Summary:    "MCP shellcode " + p.key + " denied outside allowed_roots",
								TargetPath: p.val,
								Params:     map[string]any{p.key: p.val},
								AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeNativeExecute, AllowedRoots: allowedRoots},
								Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
								HighRisk:   true,
							})
							return errToolResult(err), nil, nil
						}
					}
				}
				resp, err := s.app.ExecuteNativeShellcode(ctx, actor, args.SiteID, app.JavaNativeShellcodeInput{
					PayloadB64: args.PayloadB64, PayloadHex: args.PayloadHex, PayloadPath: payloadPath,
					DeclaredOS: args.DeclaredOS, DeclaredArch: args.DeclaredArch, DeclaredBits: args.DeclaredBits,
					EntryOffset: args.EntryOffset, ArgText: args.ArgText, ExecutionMode: args.ExecutionMode,
					ConfirmInProcess: args.ConfirmInProcess, StagingPath: stagingPath, TimeoutMS: args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"execute_native_pe",
			"Execute a Windows x86/x64 PE (.exe or .dll with optional export) inside the isolated Windows native helper process. Requires native:execute authorization.",
			"java_code_exec",
			app.ScopeNativeExecute,
			[]string{"java.code_exec.native_payload", "mcp.execute_native_pe"},
			func(ctx context.Context, req *mcp.CallToolRequest, args executeNativePEArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				payloadPath := strings.TrimSpace(args.PayloadPath)
				stagingPath := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "execute_native_pe", args.SiteID, payloadPath, app.ScopeNativeExecute)
				if denied != nil {
					return denied, nil, nil
				}
				for _, p := range []struct{ key, val string }{{"payload_path", payloadPath}, {"staging_path", stagingPath}} {
					if p.val != "" && len(allowedRoots) > 0 {
						if err := checkJavaExecMCPAllowedRoots(p.val, allowedRoots); err != nil {
							s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.execute_native_pe", args.SiteID, p.val, "path_not_allowed", &store.ActivityDetails{
								Summary:    "MCP PE " + p.key + " denied outside allowed_roots",
								TargetPath: p.val,
								Params:     map[string]any{p.key: p.val},
								AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeNativeExecute, AllowedRoots: allowedRoots},
								Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
								HighRisk:   true,
							})
							return errToolResult(err), nil, nil
						}
					}
				}
				resp, err := s.app.ExecuteNativePE(ctx, actor, args.SiteID, app.JavaNativePEInput{
					PayloadB64: args.PayloadB64, PayloadHex: args.PayloadHex, PayloadPath: payloadPath,
					ExportName: args.ExportName, StagingPath: stagingPath, TimeoutMS: args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"java_exec_native_bof",
			"Execute a Windows x86/x64 COFF Beacon Object File (BOF) inside the isolated Windows native helper process using BeaconDataPack arguments and BeaconOutput capture. Requires native:execute authorization.",
			"java_code_exec",
			app.ScopeNativeExecute,
			[]string{"java.code_exec.native_bof", "mcp.java_exec_native_bof"},
			func(ctx context.Context, req *mcp.CallToolRequest, args javaExecNativeBOFArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				bofPath := strings.TrimSpace(args.BOFPath)
				stagingPath := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "java_exec_native_bof", args.SiteID, bofPath, app.ScopeNativeExecute)
				if denied != nil {
					return denied, nil, nil
				}
				for _, p := range []struct{ key, val string }{{"bof_path", bofPath}, {"staging_path", stagingPath}} {
					if p.val != "" && len(allowedRoots) > 0 {
						if err := checkJavaExecMCPAllowedRoots(p.val, allowedRoots); err != nil {
							s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.java_exec_native_bof", args.SiteID, p.val, "path_not_allowed", &store.ActivityDetails{
								Summary:    "MCP BOF " + p.key + " denied outside allowed_roots",
								TargetPath: p.val,
								Params:     map[string]any{p.key: p.val},
								AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeNativeExecute, AllowedRoots: allowedRoots},
								Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
								HighRisk:   true,
							})
							return errToolResult(err), nil, nil
						}
					}
				}
				resp, err := s.app.ExecuteNativeBOF(ctx, actor, args.SiteID, app.JavaNativeBOFInput{
					BOFBytesB64:    args.BOFBytesB64,
					BOFBytesHex:    args.BOFBytesHex,
					BOFPath:        bofPath,
					BOFEntry:       args.BOFEntry,
					Args:           args.Args,
					BOFArgsB64:     args.BOFArgsB64,
					StagingPath:    stagingPath,
					MemoryLoadMode: args.MemoryLoadMode,
					TimeoutMS:      args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
	}
}

func (s *Server) javaInstrumentAndSecretsTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"inspect_java_instrumentation",
			"Inspect target JVM runtime instrumentation state (Instrumentation/JVMTI availability, channel, capabilities, and active ClassFileTransformers) without triggering disk bootstrap. Requires codeexec:read authorization.",
			"java_code_exec",
			app.ScopeCodeExecRead,
			[]string{"java.code_exec.instrument.status", "mcp.inspect_java_instrumentation"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectJavaInstrumentationArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				staging := strings.TrimSpace(args.StagingPath)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "inspect_java_instrumentation", args.SiteID, staging, app.ScopeCodeExecRead)
				if denied != nil {
					return denied, nil, nil
				}
				if staging != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(staging, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.inspect_java_instrumentation", args.SiteID, staging, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP instrumentation staging_path denied outside allowed_roots",
							TargetPath: staging,
							Params:     map[string]any{"staging_path": staging},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecRead, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
						})
						return errToolResult(err), nil, nil
					}
				}
				resp, err := s.app.InspectJavaInstrumentation(ctx, actor, args.SiteID, app.JavaInstrumentStatusInput{StagingPath: staging})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"manage_java_instrumentation",
			"Bootstrap dual-channel JVM Instrumentation/JVMTI (attach or jvmti_jna), open JPMS modules, list/remove ClassFileTransformers, or HotSwap live classes via redefineClasses. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{
				"java.code_exec.instrument.bootstrap",
				"java.code_exec.instrument.jpms_open",
				"java.code_exec.instrument.hotswap",
				"java.code_exec.instrument.transformers_list",
				"java.code_exec.instrument.transformers_remove",
				"mcp.manage_java_instrumentation",
			},
			func(ctx context.Context, req *mcp.CallToolRequest, args manageJavaInstrumentationArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				staging := strings.TrimSpace(args.StagingPath)
				target := staging
				if target == "" {
					target = firstNonEmptyStr(strings.TrimSpace(args.ClassName), strings.TrimSpace(args.Module), strings.TrimSpace(args.Action))
				}
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "manage_java_instrumentation", args.SiteID, target, app.ScopeCodeExecManage)
				if denied != nil {
					return denied, nil, nil
				}
				if staging != "" && len(allowedRoots) > 0 {
					if err := checkJavaExecMCPAllowedRoots(staging, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.manage_java_instrumentation", args.SiteID, staging, "path_not_allowed", &store.ActivityDetails{
							Summary:    "MCP instrumentation staging_path denied outside allowed_roots",
							TargetPath: staging,
							Params:     map[string]any{"staging_path": staging, "action": args.Action},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeCodeExecManage, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "path_not_allowed", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(err), nil, nil
					}
				}
				resp, err := s.app.ManageJavaInstrumentation(ctx, actor, args.SiteID, app.JavaInstrumentActionInput{
					Action:             args.Action,
					Channel:            args.Channel,
					StagingPath:        staging,
					Module:             args.Module,
					Package:            args.Package,
					Packages:           args.Packages,
					TargetClass:        args.TargetClass,
					ClassName:          args.ClassName,
					Name:               args.Name,
					LoaderID:           args.LoaderID,
					ClassBytesB64:      args.ClassBytesB64,
					ClassBytesHex:      args.ClassBytesHex,
					ArtifactID:         args.ArtifactID,
					TransformerHash:    args.TransformerHash,
					RetransformClasses: args.RetransformClasses,
					Force:              args.Force,
					TimeoutMS:          args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"harvest_java_secrets",
			"Harvest plaintext secrets from target JVM memory across Spring Environment, Nacos/Apollo/ConfigServer/Consul, JWT/Sa-Token, active Sessions, cloud AK/SK/STS, and Redis handles (full plaintext visibility; requires codeexec:read authorization).",
			"java_code_exec",
			app.ScopeCodeExecRead,
			[]string{"java.code_exec.secrets.scan", "mcp.harvest_java_secrets"},
			func(ctx context.Context, req *mcp.CallToolRequest, args harvestJavaSecretsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "harvest_java_secrets", args.SiteID, strings.TrimSpace(args.Filter), app.ScopeCodeExecRead); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.HarvestJavaSecrets(ctx, actor, args.SiteID, app.JavaSecretsScanInput{
					Categories: args.Categories,
					MaxItems:   args.MaxItems,
					Filter:     args.Filter,
					TimeoutMS:  args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"inspect_java_redis",
			"Execute read-only Redis inspection commands via live in-memory Redis handle reuse (RedisConnectionFactory/JedisPool/RedissonClient) or direct RESP2 socket. Rejects write/admin commands with read_only_violation. Requires codeexec:read authorization.",
			"java_code_exec",
			app.ScopeCodeExecRead,
			[]string{"java.code_exec.redis.read", "mcp.inspect_java_redis"},
			func(ctx context.Context, req *mcp.CallToolRequest, args javaRedisExecArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "inspect_java_redis", args.SiteID, strings.TrimSpace(args.Command), app.ScopeCodeExecRead); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InspectJavaRedis(ctx, actor, args.SiteID, app.JavaRedisExecInput{
					RedisHandleID: args.RedisHandleID,
					Host:          args.Host,
					Port:          args.Port,
					Username:      args.Username,
					Password:      args.Password,
					Database:      args.Database,
					SSL:           args.SSL,
					Command:       args.Command,
					Args:          args.Args,
					TimeoutMS:     args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"exec_java_redis",
			"Execute any Redis command (including mutating and administrative commands) via live in-memory Redis handle reuse or direct RESP2 socket. Requires codeexec:manage authorization.",
			"java_code_exec",
			app.ScopeCodeExecManage,
			[]string{"java.code_exec.redis.exec", "mcp.exec_java_redis"},
			func(ctx context.Context, req *mcp.CallToolRequest, args javaRedisExecArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "exec_java_redis", args.SiteID, strings.TrimSpace(args.Command), app.ScopeCodeExecManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ExecJavaRedis(ctx, actor, args.SiteID, app.JavaRedisExecInput{
					RedisHandleID: args.RedisHandleID,
					Host:          args.Host,
					Port:          args.Port,
					Username:      args.Username,
					Password:      args.Password,
					Database:      args.Database,
					SSL:           args.SSL,
					Command:       args.Command,
					Args:          args.Args,
					TimeoutMS:     args.TimeoutMS,
				})
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return errToolResult(app.ErrAccessDenied), nil, nil
					}
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
	}
}

type inspectJavaRuntimeArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:read authorization)"`
}

type inspectJavaThreadsArgs struct {
	SiteID        string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:read authorization)"`
	Action        string `json:"action,omitempty" jsonschema:"Operation: list (default), stack, or deadlock"`
	NameContains  string `json:"name_contains,omitempty" jsonschema:"Optional substring filter on thread name for list"`
	State         string `json:"state,omitempty" jsonschema:"Optional thread state filter for list (RUNNABLE, BLOCKED, WAITING, TIMED_WAITING, NEW, TERMINATED)"`
	Daemon        *bool  `json:"daemon,omitempty" jsonschema:"Optional daemon filter for list"`
	GroupContains string `json:"group_contains,omitempty" jsonschema:"Optional thread group substring filter for list"`
	Sort          string `json:"sort,omitempty" jsonschema:"Optional sort field for list: id, name, or cpu_time"`
	Page          int    `json:"page,omitempty" jsonschema:"1-indexed page number for list"`
	PageSize      int    `json:"page_size,omitempty" jsonschema:"Page size for list (default 100, max 500)"`
	ThreadID      int64  `json:"thread_id,omitempty" jsonschema:"Target thread ID for stack"`
	ThreadName    string `json:"thread_name,omitempty" jsonschema:"Target thread name for stack when thread_id is omitted"`
	MaxFrames     int    `json:"max_frames,omitempty" jsonschema:"Max stack frames for stack/deadlock"`
	IncludeLocks  *bool  `json:"include_locks,omitempty" jsonschema:"Include lock/monitor metadata for stack"`
	IncludeStacks *bool  `json:"include_stacks,omitempty" jsonschema:"Include thread stacks in deadlock report"`
}

type interruptJavaThreadArgs struct {
	SiteID   string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:manage authorization)"`
	ThreadID int64  `json:"thread_id" jsonschema:"Target thread ID to interrupt (protected/current/container threads are blocked)"`
	Reason   string `json:"reason,omitempty" jsonschema:"Optional operator reason recorded in audit history"`
}

type searchJavaObjectsArgs struct {
	SiteID             string                            `json:"site_id" jsonschema:"Target Java site ID (requires inspector:read authorization)"`
	Action             string                            `json:"action,omitempty" jsonschema:"Operation: roots (default), search, or inspect"`
	RootKind           string                            `json:"root_kind,omitempty" jsonschema:"Root kind for search/inspect: servlet_context, spring_context, thread, thread_tccl, or classloader"`
	ContextPath        string                            `json:"context_path,omitempty" jsonschema:"Optional servlet or spring context path"`
	ThreadID           int64                             `json:"thread_id,omitempty" jsonschema:"Optional thread ID for thread/thread_tccl root"`
	ThreadName         string                            `json:"thread_name,omitempty" jsonschema:"Optional thread name for thread/thread_tccl root"`
	LoaderID           string                            `json:"loader_id,omitempty" jsonschema:"Optional ClassLoader ID for classloader root"`
	ClassFilter        string                            `json:"class_filter,omitempty" jsonschema:"Class name filter for search"`
	Match              string                            `json:"match,omitempty" jsonschema:"Match mode: glob (default), contains, prefix, or exact"`
	IncludeSubtypes    bool                              `json:"include_subtypes,omitempty" jsonschema:"Match subtypes in search"`
	FieldFilter        string                            `json:"field_filter,omitempty" jsonschema:"Field name filter for search"`
	ValueFilter        string                            `json:"value_filter,omitempty" jsonschema:"Scalar field value filter for search"`
	ValueMatch         string                            `json:"value_match,omitempty" jsonschema:"Value match mode: contains (default), equals, or prefix"`
	IncludeMetaObjects bool                              `json:"include_meta_objects,omitempty" jsonschema:"Include Class/ClassLoader meta-objects in search"`
	MaxDepth           int                               `json:"max_depth,omitempty" jsonschema:"Max traversal depth for search"`
	MaxNodes           int                               `json:"max_nodes,omitempty" jsonschema:"Max visited nodes for search"`
	MaxResults         int                               `json:"max_results,omitempty" jsonschema:"Max results returned for search"`
	MaxFields          int                               `json:"max_fields,omitempty" jsonschema:"Max fields returned for inspect"`
	MaxArrayLength     int                               `json:"max_array_length,omitempty" jsonschema:"Max array elements previewed"`
	MaxStringLength    int                               `json:"max_string_length,omitempty" jsonschema:"Max string length previewed"`
	TimeoutMS          int                               `json:"timeout_ms,omitempty" jsonschema:"Traversal timeout in milliseconds"`
	Path               []javainspector.ObjectPathSegment `json:"path,omitempty" jsonschema:"Structured path segments for inspect"`
}

type searchJavaClassesArgs struct {
	SiteID         string   `json:"site_id" jsonschema:"Target Java site ID (requires inspector:read authorization)"`
	Action         string   `json:"action,omitempty" jsonschema:"Operation: search (default), info, bytecode, decompile, tamper_check, or stub_metadata"`
	Pattern        string   `json:"pattern,omitempty" jsonschema:"Class name pattern for search"`
	Match          string   `json:"match,omitempty" jsonschema:"Match mode: contains (default), exact, prefix, or glob"`
	ClassName      string   `json:"class_name,omitempty" jsonschema:"Fully qualified class name for info/bytecode/decompile/tamper_check/stub_metadata"`
	ClassNames     []string `json:"class_names,omitempty" jsonschema:"Optional list of fully qualified class names for stub_metadata"`
	LoaderID       string   `json:"loader_id,omitempty" jsonschema:"Optional ClassLoader ID disambiguator"`
	Source         string   `json:"source,omitempty" jsonschema:"Search source: all (default), loaded, observed, or classpath"`
	BytecodeSource string   `json:"bytecode_source,omitempty" jsonschema:"Bytecode source for bytecode/decompile: auto (default), memory, or disk"`
	TamperCheck    bool     `json:"tamper_check,omitempty" jsonschema:"When true, compare live JVM memory bytecode against disk bytecode (SHA-256 and CFR diff)"`
	Page           int      `json:"page,omitempty" jsonschema:"1-indexed page number for search"`
	PageSize       int      `json:"page_size,omitempty" jsonschema:"Page size for search"`
	MaxMembers     int      `json:"max_members,omitempty" jsonschema:"Max fields/methods for info"`
	MaxBytes       int      `json:"max_bytes,omitempty" jsonschema:"Max raw bytecode size in bytes for bytecode/decompile/tamper_check"`
	Offset         int      `json:"offset,omitempty" jsonschema:"Optional byte offset for chunked bytecode retrieval"`
	ChunkBytes     int      `json:"chunk_bytes,omitempty" jsonschema:"Optional chunk size in bytes (up to 196608) for chunked bytecode retrieval"`
	MaxDepth       int      `json:"max_depth,omitempty" jsonschema:"Optional superclass/interface closure depth for stub_metadata (0-2)"`
	MaxClasses     int      `json:"max_classes,omitempty" jsonschema:"Optional maximum stub classes returned for stub_metadata (1-128)"`
}

type inspectJavaClassloadersArgs struct {
	SiteID             string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:read authorization)"`
	FocusLoaderID      string `json:"focus_loader_id,omitempty" jsonschema:"Optional ClassLoader ID to focus subtree"`
	IncludeURLs        *bool  `json:"include_urls,omitempty" jsonschema:"Include URLClassLoader URLs"`
	IncludeThreadRefs  *bool  `json:"include_thread_refs,omitempty" jsonschema:"Include thread TCCL references"`
	IncludeContextRefs *bool  `json:"include_context_refs,omitempty" jsonschema:"Include container context references"`
	MaxDepth           int    `json:"max_depth,omitempty" jsonschema:"Max tree depth"`
	MaxNodes           int    `json:"max_nodes,omitempty" jsonschema:"Max tree nodes"`
	MaxURLsPerLoader   int    `json:"max_urls_per_loader,omitempty" jsonschema:"Max URLs per loader"`
}

type inspectJavaHeapArgs struct {
	SiteID string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:read authorization)"`
}

type histogramJavaHeapArgs struct {
	SiteID      string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:manage authorization)"`
	Top         int    `json:"top,omitempty" jsonschema:"Max classes to return (default 100, max 1000)"`
	AllObjects  *bool  `json:"all_objects,omitempty" jsonschema:"Include unreachable objects (default true; false omits -all and triggers a Full GC pause)"`
	ClassFilter string `json:"class_filter,omitempty" jsonschema:"Optional class name substring filter"`
}

type dumpJavaHeapArgs struct {
	SiteID    string `json:"site_id" jsonschema:"Target Java site ID (requires inspector:manage authorization)"`
	Path      string `json:"path,omitempty" jsonschema:"Optional output .hprof path on target filesystem"`
	Live      *bool  `json:"live,omitempty" jsonschema:"Dump only live objects (default true)"`
	Overwrite *bool  `json:"overwrite,omitempty" jsonschema:"Overwrite existing output file (default true)"`
	TimeoutMS uint32 `json:"timeout_ms,omitempty" jsonschema:"Dump timeout in milliseconds (10000..600000, default 180000)"`
}

func (s *Server) ensureJavaInspectorSite(ctx context.Context, actor app.Actor, toolName, siteID, targetPath, requiredScope string) *mcp.CallToolResult {
	st, err := s.app.GetSite(ctx, siteID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp."+toolName, siteID, targetPath, "access_denied", &store.ActivityDetails{
				Summary:    "MCP java inspector target site not found",
				TargetPath: targetPath,
				AuthScope:  &store.ActivityAuthScope{RequiredScope: requiredScope},
				Result:     map[string]any{"error_code": "access_denied"},
			})
			return errToolResult(app.ErrAccessDenied)
		}
		return errToolResult(err)
	}
	if !strings.EqualFold(st.Runtime, "java") {
		uErr := &javainspector.Error{
			Code:    "unsupported_runtime",
			Message: fmt.Sprintf("java.inspector is only available for java sites (got %q)", st.Runtime),
		}
		s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp."+toolName, siteID, targetPath, uErr.Code, &store.ActivityDetails{
			Summary:    "MCP java inspector rejected for non-Java site",
			TargetPath: targetPath,
			Params:     map[string]any{"runtime": st.Runtime},
			AuthScope:  &store.ActivityAuthScope{RequiredScope: requiredScope},
			Result:     map[string]any{"error_code": uErr.Code, "error_message": uErr.Message},
		})
		return errToolResult(uErr)
	}
	return nil
}

func (s *Server) javaInspectorTools() []ToolSpec {
	return []ToolSpec{
		newToolSpec(
			"inspect_java_runtime",
			"Probe a Java target JVM for Java Inspector capabilities (inline, does not occupy connector LRU cache slots). Requires inspector:read authorization.",
			"java_inspector",
			app.ScopeJavaInspectorRead,
			[]string{"java.inspector.probe", "mcp.inspect_java_runtime"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectJavaRuntimeArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "inspect_java_runtime", args.SiteID, "runtime", app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "inspect_java_runtime", args.SiteID, "runtime", app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.ProbeJavaInspector(ctx, actor, args.SiteID)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"inspect_java_threads",
			"Inspect Java threads (list, stack trace, or deadlock detection) via java.inspector.threads. Requires inspector:read authorization.",
			"java_inspector",
			app.ScopeJavaInspectorRead,
			[]string{"java.inspector.threads", "mcp.inspect_java_threads"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectJavaThreadsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "inspect_java_threads", args.SiteID, "threads", app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "inspect_java_threads", args.SiteID, "threads", app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				action := strings.ToLower(strings.TrimSpace(args.Action))
				if action == "" {
					action = "list"
				}
				var (
					resp *app.JavaInspectorEnvelope
					err  error
				)
				switch action {
				case "list":
					resp, err = s.app.InspectJavaThreadsList(ctx, actor, args.SiteID, javainspector.ThreadsListRequest{
						NameContains:  args.NameContains,
						State:         args.State,
						Daemon:        args.Daemon,
						GroupContains: args.GroupContains,
						Sort:          args.Sort,
						Page:          args.Page,
						PageSize:      args.PageSize,
					})
				case "stack":
					resp, err = s.app.InspectJavaThreadStack(ctx, actor, args.SiteID, javainspector.ThreadsStackRequest{
						ThreadID:     args.ThreadID,
						ThreadName:   args.ThreadName,
						MaxFrames:    args.MaxFrames,
						IncludeLocks: args.IncludeLocks,
					})
				case "deadlock":
					resp, err = s.app.InspectJavaThreadDeadlocks(ctx, actor, args.SiteID, javainspector.ThreadsDeadlockRequest{
						IncludeStacks: args.IncludeStacks,
						MaxFrames:     args.MaxFrames,
					})
				default:
					s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.inspect_java_threads", args.SiteID, action, "invalid_action", &store.ActivityDetails{
						Summary:    "MCP inspect_java_threads rejected invalid action",
						TargetPath: action,
						AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeJavaInspectorRead},
						Result:     map[string]any{"error_code": "invalid_action"},
					})
					return errToolResult(&javainspector.Error{Code: "invalid_action", Message: "action must be list, stack, or deadlock"}), nil, nil
				}
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"interrupt_java_thread",
			"Send Thread.interrupt() to a non-protected target JVM thread (current/container/system threads are blocked). Requires inspector:manage authorization.",
			"java_inspector",
			app.ScopeJavaInspectorManage,
			[]string{"java.inspector.thread_interrupt", "mcp.interrupt_java_thread"},
			func(ctx context.Context, req *mcp.CallToolRequest, args interruptJavaThreadArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "interrupt_java_thread", args.SiteID, fmt.Sprintf("thread:%d", args.ThreadID), app.ScopeJavaInspectorManage); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "interrupt_java_thread", args.SiteID, fmt.Sprintf("thread:%d", args.ThreadID), app.ScopeJavaInspectorManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InterruptJavaThread(ctx, actor, args.SiteID, javainspector.ThreadInterruptRequest{
					ThreadID: args.ThreadID,
					Reason:   args.Reason,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"search_java_objects",
			"Discover object roots, search the JVM object graph safely (without invoking app getters/toString/equals/hashCode), or inspect an object by structured path via java.inspector.objects. Requires inspector:read authorization.",
			"java_inspector",
			app.ScopeJavaInspectorRead,
			[]string{"java.inspector.objects", "mcp.search_java_objects"},
			func(ctx context.Context, req *mcp.CallToolRequest, args searchJavaObjectsArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "search_java_objects", args.SiteID, args.RootKind, app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "search_java_objects", args.SiteID, args.RootKind, app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				action := strings.ToLower(strings.TrimSpace(args.Action))
				if action == "" {
					action = "roots"
				}
				var (
					resp *app.JavaInspectorEnvelope
					err  error
				)
				switch action {
				case "roots":
					resp, err = s.app.InspectJavaObjectRoots(ctx, actor, args.SiteID)
				case "search":
					resp, err = s.app.SearchJavaObjects(ctx, actor, args.SiteID, javainspector.ObjectsSearchRequest{
						RootKind:           args.RootKind,
						ContextPath:        args.ContextPath,
						ThreadID:           args.ThreadID,
						ThreadName:         args.ThreadName,
						LoaderID:           args.LoaderID,
						ClassFilter:        args.ClassFilter,
						Match:              args.Match,
						IncludeSubtypes:    args.IncludeSubtypes,
						FieldFilter:        args.FieldFilter,
						ValueFilter:        args.ValueFilter,
						ValueMatch:         args.ValueMatch,
						IncludeMetaObjects: args.IncludeMetaObjects,
						MaxDepth:           args.MaxDepth,
						MaxNodes:           args.MaxNodes,
						MaxResults:         args.MaxResults,
						MaxArrayLength:     args.MaxArrayLength,
						MaxStringLength:    args.MaxStringLength,
						TimeoutMS:          args.TimeoutMS,
					})
				case "inspect":
					resp, err = s.app.InspectJavaObject(ctx, actor, args.SiteID, javainspector.ObjectsInspectRequest{
						RootKind:        args.RootKind,
						ContextPath:     args.ContextPath,
						ThreadID:        args.ThreadID,
						ThreadName:      args.ThreadName,
						LoaderID:        args.LoaderID,
						Path:            args.Path,
						MaxFields:       args.MaxFields,
						MaxArrayLength:  args.MaxArrayLength,
						MaxStringLength: args.MaxStringLength,
					})
				default:
					s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.search_java_objects", args.SiteID, action, "invalid_action", &store.ActivityDetails{
						Summary:    "MCP search_java_objects rejected invalid action",
						TargetPath: action,
						AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeJavaInspectorRead},
						Result:     map[string]any{"error_code": "invalid_action"},
					})
					return errToolResult(&javainspector.Error{Code: "invalid_action", Message: "action must be roots, search, or inspect"}), nil, nil
				}
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"search_java_classes",
			"Search loaded/classpath classes, inspect class metadata (including safe static field previews), fetch raw class bytecode (auto/memory/disk, optionally chunked), decompile via local CFR 0.152, run memory-vs-disk tamper_check, or extract stub_metadata. Requires inspector:read authorization.",
			"java_inspector",
			app.ScopeJavaInspectorRead,
			[]string{"java.inspector.classes", "mcp.search_java_classes"},
			func(ctx context.Context, req *mcp.CallToolRequest, args searchJavaClassesArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				targetPath := strings.TrimSpace(args.ClassName)
				if targetPath == "" {
					targetPath = strings.TrimSpace(args.Pattern)
				}
				if _, denied := s.authorizePluginTool(ctx, actor, "search_java_classes", args.SiteID, targetPath, app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "search_java_classes", args.SiteID, targetPath, app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				action := strings.ToLower(strings.TrimSpace(args.Action))
				if action == "" {
					if args.TamperCheck && strings.TrimSpace(args.ClassName) != "" && strings.TrimSpace(args.Pattern) == "" {
						action = "tamper_check"
					} else {
						action = "search"
					}
				}
				var (
					resp *app.JavaInspectorEnvelope
					err  error
				)
				switch action {
				case "search":
					resp, err = s.app.SearchJavaClasses(ctx, actor, args.SiteID, javainspector.ClassesSearchRequest{
						Pattern:  args.Pattern,
						Match:    args.Match,
						LoaderID: args.LoaderID,
						Source:   args.Source,
						Page:     args.Page,
						PageSize: args.PageSize,
					})
				case "info":
					resp, err = s.app.GetJavaClassInfo(ctx, actor, args.SiteID, javainspector.ClassesInfoRequest{
						ClassName:  args.ClassName,
						LoaderID:   args.LoaderID,
						MaxMembers: args.MaxMembers,
					})
				case "bytecode":
					resp, err = s.app.GetJavaClassBytecode(ctx, actor, args.SiteID, javainspector.ClassesBytecodeRequest{
						ClassName:      args.ClassName,
						LoaderID:       args.LoaderID,
						BytecodeSource: args.BytecodeSource,
						MaxBytes:       args.MaxBytes,
						Offset:         args.Offset,
						ChunkBytes:     args.ChunkBytes,
					})
				case "decompile":
					resp, err = s.app.DecompileJavaClass(ctx, actor, args.SiteID, javainspector.ClassesDecompileRequest{
						ClassName:      args.ClassName,
						LoaderID:       args.LoaderID,
						BytecodeSource: args.BytecodeSource,
						MaxBytes:       args.MaxBytes,
					})
				case "tamper_check":
					resp, err = s.app.CompareJavaClassBytecode(ctx, actor, args.SiteID, javainspector.ClassesTamperCheckRequest{
						ClassName: args.ClassName,
						LoaderID:  args.LoaderID,
						MaxBytes:  args.MaxBytes,
					})
				case "stub_metadata":
					resp, err = s.app.GetJavaClassStubMetadata(ctx, actor, args.SiteID, javainspector.ClassesStubMetadataRequest{
						ClassName:  args.ClassName,
						ClassNames: args.ClassNames,
						LoaderID:   args.LoaderID,
						MaxDepth:   args.MaxDepth,
						MaxClasses: args.MaxClasses,
					})
				default:
					s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.search_java_classes", args.SiteID, action, "invalid_action", &store.ActivityDetails{
						Summary:    "MCP search_java_classes rejected invalid action",
						TargetPath: action,
						AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeJavaInspectorRead},
						Result:     map[string]any{"error_code": "invalid_action"},
					})
					return errToolResult(&javainspector.Error{Code: "invalid_action", Message: "action must be search, info, bytecode, decompile, tamper_check, or stub_metadata"}), nil, nil
				}
				if err != nil {
					return errToolResult(err), nil, nil
				}
				out, err := toMapChecked(resp)
				if err != nil {
					return errToolResult(fmt.Errorf("marshal tool output: %w", err)), nil, nil
				}
				if args.TamperCheck && (action == "bytecode" || action == "decompile") {
					if tcResp, tcErr := s.app.CompareJavaClassBytecode(ctx, actor, args.SiteID, javainspector.ClassesTamperCheckRequest{
						ClassName: args.ClassName,
						LoaderID:  args.LoaderID,
						MaxBytes:  args.MaxBytes,
					}); tcErr == nil && tcResp != nil {
						out["tamper_check"] = tcResp.Data
					}
				}
				return nil, out, nil
			},
		),
		newToolSpec(
			"inspect_java_classloaders",
			"Inspect the target JVM ClassLoader hierarchy tree, URLs, thread TCCL refs, and container context refs via java.inspector.classloaders. Requires inspector:read authorization.",
			"java_inspector",
			app.ScopeJavaInspectorRead,
			[]string{"java.inspector.classloaders", "mcp.inspect_java_classloaders"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectJavaClassloadersArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "inspect_java_classloaders", args.SiteID, args.FocusLoaderID, app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "inspect_java_classloaders", args.SiteID, args.FocusLoaderID, app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InspectJavaClassloaders(ctx, actor, args.SiteID, javainspector.ClassloadersTreeRequest{
					FocusLoaderID:      args.FocusLoaderID,
					IncludeURLs:        args.IncludeURLs,
					IncludeThreadRefs:  args.IncludeThreadRefs,
					IncludeContextRefs: args.IncludeContextRefs,
					MaxDepth:           args.MaxDepth,
					MaxNodes:           args.MaxNodes,
					MaxURLsPerLoader:   args.MaxURLsPerLoader,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"inspect_java_heap",
			"Inspect target JVM heap/memory pool/GC summary via java.memory_dump v1.1.0 info action. Requires inspector:read authorization.",
			"java_inspector",
			app.ScopeJavaInspectorRead,
			[]string{"java.inspector.heap_info", "mcp.inspect_java_heap"},
			func(ctx context.Context, req *mcp.CallToolRequest, args inspectJavaHeapArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "inspect_java_heap", args.SiteID, "heap:info", app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "inspect_java_heap", args.SiteID, "heap:info", app.ScopeJavaInspectorRead); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.InspectJavaHeapInfo(ctx, actor, args.SiteID)
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"histogram_java_heap",
			"Run HotSpot DiagnosticCommand.gcClassHistogram via java.memory_dump v1.1.0 (all_objects defaults to true; false omits -all and triggers a Full GC pause). Requires inspector:manage authorization.",
			"java_inspector",
			app.ScopeJavaInspectorManage,
			[]string{"java.inspector.heap_histogram", "mcp.histogram_java_heap"},
			func(ctx context.Context, req *mcp.CallToolRequest, args histogramJavaHeapArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				if _, denied := s.authorizePluginTool(ctx, actor, "histogram_java_heap", args.SiteID, "heap:histogram", app.ScopeJavaInspectorManage); denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "histogram_java_heap", args.SiteID, "heap:histogram", app.ScopeJavaInspectorManage); denied != nil {
					return denied, nil, nil
				}
				resp, err := s.app.HistogramJavaHeap(ctx, actor, args.SiteID, javainspector.HeapHistogramRequest{
					Top:         args.Top,
					AllObjects:  args.AllObjects,
					ClassFilter: args.ClassFilter,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
		newToolSpec(
			"dump_java_heap",
			"Dump target JVM heap to an .hprof file via java.memory_dump v1.1.0 (enforces allowed_roots when configured; live and overwrite default to true). Requires inspector:manage authorization.",
			"java_inspector",
			app.ScopeJavaInspectorManage,
			[]string{"java.inspector.heap_dump", "mcp.dump_java_heap"},
			func(ctx context.Context, req *mcp.CallToolRequest, args dumpJavaHeapArgs) (*mcp.CallToolResult, map[string]any, error) {
				ctx, cleanup := withToolContext(ctx, req)
				defer cleanup()
				actor := actorFromCtx(ctx)
				path := strings.TrimSpace(args.Path)
				allowedRoots, denied := s.authorizePluginTool(ctx, actor, "dump_java_heap", args.SiteID, path, app.ScopeJavaInspectorManage)
				if denied != nil {
					return denied, nil, nil
				}
				if denied := s.ensureJavaInspectorSite(ctx, actor, "dump_java_heap", args.SiteID, path, app.ScopeJavaInspectorManage); denied != nil {
					return denied, nil, nil
				}
				if len(allowedRoots) > 0 && path != "" {
					if err := fsmanager.CheckAllowedRoots(path, allowedRoots); err != nil {
						s.app.LogMCPDeniedWithDetails(ctx, actor.ClientID, actor.RequestID, "mcp.dump_java_heap", args.SiteID, path, "permission_denied", &store.ActivityDetails{
							Summary:    "MCP heap dump path denied outside allowed_roots",
							TargetPath: path,
							Params:     map[string]any{"path": path},
							AuthScope:  &store.ActivityAuthScope{RequiredScope: app.ScopeJavaInspectorManage, AllowedRoots: allowedRoots},
							Result:     map[string]any{"error_code": "permission_denied", "error_message": err.Error()},
							HighRisk:   true,
						})
						return errToolResult(&javainspector.Error{Code: "permission_denied", Message: err.Error()}), nil, nil
					}
				}
				resp, err := s.app.DumpJavaHeap(ctx, actor, args.SiteID, javainspector.HeapDumpRequest{
					Path:         path,
					Live:         args.Live,
					Overwrite:    args.Overwrite,
					TimeoutMS:    args.TimeoutMS,
					AllowedRoots: allowedRoots,
				})
				if err != nil {
					return errToolResult(err), nil, nil
				}
				return okToolResult(resp)
			},
		),
	}
}
