package java

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/ntlv"
	"noone/internal/javaexec"
)

type JavaJARLoadInput struct {
	Action      string               `json:"action,omitempty"` // load_disk | load_memory | assemble_begin | assemble_append | assemble_commit | assemble_abort
	Path        string               `json:"path,omitempty"`
	JarBytesB64 string               `json:"jar_bytes_b64,omitempty"`
	ArtifactID  string               `json:"artifact_id,omitempty"`
	Label       string               `json:"label,omitempty"`
	Parent      *javaexec.ParentSpec `json:"parent,omitempty"`
	UploadID    string               `json:"upload_id,omitempty"`
	TotalBytes  int                  `json:"total_bytes,omitempty"`
	SHA256      string               `json:"sha256,omitempty"`
	ChunkB64    string               `json:"chunk_b64,omitempty"`
	TimeoutMS   uint32               `json:"timeout_ms,omitempty"`
}

type JavaJARInspectInput struct {
	Action           string `json:"action,omitempty"` // list_jars | list_classes | describe
	JarID            string `json:"jar_id,omitempty"`
	Offset           int    `json:"offset,omitempty"`
	Limit            int    `json:"limit,omitempty"`
	Query            string `json:"query,omitempty"`
	IncludeResources bool   `json:"include_resources,omitempty"`
	ClassName        string `json:"class_name,omitempty"`
	ResourceName     string `json:"resource_name,omitempty"`
}

type JavaJARInvokeInput struct {
	Action     string   `json:"action,omitempty"` // invoke | run_main
	JarID      string   `json:"jar_id"`
	ClassName  string   `json:"class_name,omitempty"`
	Method     string   `json:"method,omitempty"`
	Args       string   `json:"args,omitempty"`
	InvokeArgs []string `json:"invoke_args,omitempty"`
	TimeoutMS  uint32   `json:"timeout_ms,omitempty"`
}

type JavaJARUnloadInput struct {
	JarID string `json:"jar_id"`
	Force bool   `json:"force,omitempty"`
}

type JavaJNARuntimeInput struct {
	Action         string         `json:"action,omitempty"` // status | install | uninstall | bridge_has | bridge_describe | bridge_acquire | bridge_invoke | bridge_release | bridge_status
	StagingPath    string         `json:"staging_path,omitempty"`
	Force          bool           `json:"force,omitempty"`
	MemoryLoadMode string         `json:"memory_load_mode,omitempty"`
	ToolID         string         `json:"tool_id,omitempty"`
	ConsumerID     string         `json:"consumer_id,omitempty"`
	LeaseID        string         `json:"lease_id,omitempty"`
	ToolAction     string         `json:"tool_action,omitempty"`
	CallArgs       map[string]any `json:"call_args,omitempty"`
}

type JavaJNAArgSpec struct {
	Type  string `json:"type"`
	Value any    `json:"value,omitempty"`
	Size  int64  `json:"size,omitempty"`
	Wide  bool   `json:"wide,omitempty"`
}

type JavaJNAOutParam struct {
	Index       int    `json:"index"`
	Type        string `json:"type"`
	Size        int64  `json:"size"`
	Value       string `json:"value,omitempty"`
	BytesBase64 string `json:"bytes_base64,omitempty"`
	Hex         string `json:"hex,omitempty"`
	UTF8Preview string `json:"utf8_preview,omitempty"`
}

type JavaJNACallOnceData struct {
	OK            bool              `json:"ok"`
	Library       string            `json:"library"`
	Symbol        string            `json:"symbol"`
	ReturnType    string            `json:"return_type"`
	ReturnValue   any               `json:"return_value"`
	ReturnHex     string            `json:"return_hex,omitempty"`
	LastError     *int              `json:"last_error,omitempty"`
	AutoInstalled bool              `json:"auto_installed,omitempty"`
	OutParams     []JavaJNAOutParam `json:"out_params,omitempty"`
}

type JavaJNANativeInput struct {
	Action           string           `json:"action"` // call_once | load_library | get_function | invoke | alloc | alloc_string | read_memory | write_memory | read_string | write_string | free | release_library | list_handles
	Library          string           `json:"library,omitempty"`
	LibID            string           `json:"lib_id,omitempty"`
	Symbol           string           `json:"symbol,omitempty"`
	CallFlags        int              `json:"call_flags,omitempty"`
	FnID             string           `json:"fn_id,omitempty"`
	ReturnType       string           `json:"return_type,omitempty"`
	ReturnLength     int              `json:"return_length,omitempty"`
	NativeArgs       []JavaJNAArgSpec `json:"args,omitempty"`
	CaptureLastError bool             `json:"capture_last_error,omitempty"`
	AutoInstall      *bool            `json:"auto_install,omitempty"`
	StagingPath      string           `json:"staging_path,omitempty"`
	Size             int64            `json:"size,omitempty"`
	Wide             bool             `json:"wide,omitempty"`
	Value            string           `json:"value,omitempty"`
	HandleID         string           `json:"handle_id,omitempty"`
	MemID            string           `json:"mem_id,omitempty"`
	StrID            string           `json:"str_id,omitempty"`
	Address          string           `json:"address,omitempty"`
	Offset           int64            `json:"offset,omitempty"`
	Length           int              `json:"length,omitempty"`
	DataB64          string           `json:"data_b64,omitempty"`
	Hex              string           `json:"hex,omitempty"`
}

type JavaNativeProbeInput struct {
	StagingPath    string `json:"staging_path,omitempty"`
	VerifyHelper   bool   `json:"verify_helper,omitempty"`
	MemoryLoadMode string `json:"memory_load_mode,omitempty"`
}

type JavaNativeShellcodeInput struct {
	PayloadB64       string `json:"payload_b64,omitempty"`
	PayloadHex       string `json:"payload_hex,omitempty"`
	PayloadPath      string `json:"payload_path,omitempty"`
	DeclaredOS       string `json:"declared_os"`
	DeclaredArch     string `json:"declared_arch"`
	DeclaredBits     string `json:"declared_bits"`
	EntryOffset      int    `json:"entry_offset,omitempty"`
	ArgText          string `json:"arg_text,omitempty"`
	ExecutionMode    string `json:"execution_mode,omitempty"` // helper | in_process
	ConfirmInProcess bool   `json:"confirm_in_process,omitempty"`
	MemoryLoadMode   string `json:"memory_load_mode,omitempty"`
	StagingPath      string `json:"staging_path,omitempty"`
	TimeoutMS        uint32 `json:"timeout_ms,omitempty"`
}

type JavaNativePEInput struct {
	PayloadB64     string `json:"payload_b64,omitempty"`
	PayloadHex     string `json:"payload_hex,omitempty"`
	PayloadPath    string `json:"payload_path,omitempty"`
	ExportName     string `json:"export_name,omitempty"`
	ArgText        string `json:"arg_text,omitempty"`
	MemoryLoadMode string `json:"memory_load_mode,omitempty"`
	StagingPath    string `json:"staging_path,omitempty"`
	TimeoutMS      uint32 `json:"timeout_ms,omitempty"`
}

type JavaNativeBOFInput struct {
	BOFBytesB64    string            `json:"bof_bytes_b64,omitempty"`
	BOFBytesHex    string            `json:"bof_bytes_hex,omitempty"`
	BOFPath        string            `json:"bof_path,omitempty"`
	BOFEntry       string            `json:"bof_entry,omitempty"`
	Args           []javaexec.BOFArg `json:"args,omitempty"`
	BOFArgsB64     string            `json:"bof_args_b64,omitempty"`
	MemoryLoadMode string            `json:"memory_load_mode,omitempty"`
	StagingPath    string            `json:"staging_path,omitempty"`
	TimeoutMS      uint32            `json:"timeout_ms,omitempty"`
}

func ApplyAllowedRootsArg(args map[string]any, allowedRoots []string) {
	if len(allowedRoots) > 0 && args != nil {
		args["allowed_roots"] = []byte(strings.Join(allowedRoots, "\n"))
	}
}

func DecisionForJavaExecCode(errCode string) string {
	if errCode == "path_not_allowed" {
		return "deny"
	}
	return "allow"
}

func DecodeJARUploadChunk(chunkB64 string) ([]byte, error) {
	var b strings.Builder
	b.Grow(len(chunkB64))
	for i := 0; i < len(chunkB64); i++ {
		switch chunkB64[i] {
		case ' ', '\t', '\r', '\n':
		default:
			b.WriteByte(chunkB64[i])
		}
	}
	clean := b.String()
	if clean == "" {
		return nil, &javaexec.Error{Code: "invalid_input", Message: "chunk_b64 must not be empty"}
	}
	raw, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		return nil, &javaexec.Error{Code: "invalid_input", Message: "invalid base64 chunk_b64: " + err.Error()}
	}
	if len(raw) == 0 {
		return nil, &javaexec.Error{Code: "invalid_input", Message: "decoded chunk_b64 is empty"}
	}
	if len(raw) > javaexec.JARChunkBytes {
		return nil, &javaexec.Error{
			Code:    "payload_too_large",
			Message: fmt.Sprintf("chunk size %d exceeds limit of %d bytes", len(raw), javaexec.JARChunkBytes),
		}
	}
	return raw, nil
}

func IsValidOptionalSHA256Hex(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	if len(trimmed) != 64 {
		return false
	}
	_, err := hex.DecodeString(trimmed)
	return err == nil
}

func ActorSource(actor hostdeps.Actor, mcpName string) string {
	if actor.Type == "mcp" {
		return mcpName
	}
	return "java_exec"
}

func ToNTLVMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		switch val := v.(type) {
		case string:
			out[k] = []byte(val)
		case []byte:
			out[k] = val
		case bool:
			out[k] = val
		case int:
			out[k] = int32(val)
		case int64:
			out[k] = val
		case float64:
			out[k] = []byte(strconv.FormatFloat(val, 'g', -1, 64))
		case map[string]any:
			out[k] = ToNTLVMap(val)
		case []any:
			arr := make([]any, len(val))
			for i, item := range val {
				if m, ok := item.(map[string]any); ok {
					arr[i] = ToNTLVMap(m)
				} else {
					arr[i] = []byte(fmt.Sprint(item))
				}
			}
			out[k] = arr
		case nil:
		default:
			out[k] = []byte(fmt.Sprint(val))
		}
	}
	return out
}

func NTLVStringMap(raw map[string]any) map[string]string {
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		out[k] = ntlv.ScalarString(v)
	}
	return out
}

func FormatBytecodeTarget(className, method string) string {
	if className == "" {
		return method
	}
	return className + "#" + method
}

func BoolFlag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func FirstPositiveInt(a, b int) int {
	if a > 0 {
		return a
	}
	return b
}

func JavaExecErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	if je, ok := errors.AsType[*javaexec.Error](err); ok && je.Message != "" {
		return je.Message
	}
	return err.Error()
}
