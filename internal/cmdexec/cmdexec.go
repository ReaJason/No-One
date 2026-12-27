package cmdexec

import (
	"context"
	"strconv"
	"strings"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
)

const (
	PluginID         = "cmd.exec"
	PluginVer        = "1.0.0"
	DefaultTimeoutMS = 10000
	MaxTimeoutMS     = 25000

	BackendAuto           = "auto"
	BackendProcessBuilder = "process_builder"
	BackendForkAndExec    = "fork_and_exec"
	BackendJNA            = "jna"
	BackendFFM            = "ffm"
	BackendNativeHelper   = "native_helper"
)

// Error represents a standardized cmd.exec plugin error.
type Error struct {
	Code    string `json:"error_code"`
	Message string `json:"error_message"`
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

type ExecRequest struct {
	Cmd             string `json:"cmd"`
	Cwd             string `json:"cwd,omitempty"`
	Shell           string `json:"shell,omitempty"`            // auto | sh | bash | cmd | powershell (or an absolute POSIX shell path)
	ShellPath       string `json:"shell_path,omitempty"`       // Optional absolute POSIX shell executable, e.g. /bin/sh or /bin/bash
	CommandTemplate string `json:"command_template,omitempty"` // Optional wrapper using {{command}} / {{cmd}} as the command placeholder
	Backend         string `json:"backend,omitempty"`          // auto | process_builder | fork_and_exec | jna | ffm | native_helper
	Encoding        string `json:"encoding,omitempty"`         // auto | utf-8 | gbk | gb18030 | big5 | shift_jis | euc-kr | utf-16le | utf-16be | windows-1252 | ...
	Identity        string `json:"identity,omitempty"`         // original | elevated
	TimeoutMS       int    `json:"timeout_ms,omitempty"`
	HintCharset     string `json:"-"` // Optional host/runtime charset hint supplied by control plane (never serialized over WebAPI/MCP).
	// EnforceOpsec is set by the WebAPI and MCP transports. It is never
	// accepted from request JSON; direct Service callers (tests, internal
	// jobs) can leave it false.
	EnforceOpsec bool `json:"-"`
}

func NormalizeBackend(raw string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	norm = strings.ReplaceAll(norm, "-", "_")
	switch norm {
	case "", BackendAuto:
		return BackendAuto, nil
	case BackendProcessBuilder, "processbuilder":
		return BackendProcessBuilder, nil
	case BackendForkAndExec, "forkandexec":
		return BackendForkAndExec, nil
	case BackendJNA:
		return BackendJNA, nil
	case BackendFFM:
		return BackendFFM, nil
	case BackendNativeHelper, "nativehelper":
		return BackendNativeHelper, nil
	default:
		return "", &Error{
			Code:    "invalid_backend",
			Message: "unsupported backend " + raw + " (expected auto, process_builder, fork_and_exec, jna, ffm, or native_helper)",
		}
	}
}

type PrivilegeInfo struct {
	RequestedIdentity string `json:"requested_identity"`
	EffectiveIdentity string `json:"effective_identity"`
	IdentityLabel     string `json:"identity_label,omitempty"`
	Elevated          bool   `json:"elevated"`
	Scope             string `json:"scope,omitempty"`
	ExecutorKind      string `json:"executor_kind,omitempty"`
}

type ExecResponse struct {
	ExitCode       int            `json:"exit_code"`
	Stdout         string         `json:"stdout"`
	Stderr         string         `json:"stderr"`
	Cwd            string         `json:"cwd"`
	Shell          string         `json:"shell,omitempty"`
	Backend        string         `json:"backend"`
	FallbackReason string         `json:"fallback_reason,omitempty"`
	Encoding       string         `json:"encoding,omitempty"`
	DurationMS     int64          `json:"duration_ms"`
	Truncated      bool           `json:"truncated"`
	TimedOut       bool           `json:"timed_out,omitempty"`
	Privilege      *PrivilegeInfo `json:"privilege,omitempty"`
}

// Client invokes cmd.exec v1.0.0 over an NNEP/3.0 endpoint session.
type Client struct {
	pc      session.EndpointSession
	payload []byte
	sha256  []byte
	entry   string
}

func NewClient(pc session.EndpointSession, payload []byte, entry string) *Client {
	return &Client{
		pc:      pc,
		payload: payload,
		sha256:  session.ComputePluginSHA256(payload),
		entry:   entry,
	}
}

func (c *Client) Exec(req ExecRequest) (*ExecResponse, error) {
	return c.ExecContext(context.Background(), req)
}

func (c *Client) ExecContext(ctx context.Context, req ExecRequest) (*ExecResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := strings.TrimSpace(req.Cmd)
	if cmd == "" {
		return nil, &Error{Code: "invalid_command", Message: "command is required"}
	}
	preparedCmd, preparedShell, err := PrepareExecCommand(
		cmd,
		req.Shell,
		req.ShellPath,
		req.CommandTemplate,
	)
	if err != nil {
		return nil, err
	}
	requestedEncoding, err := NormalizeEncoding(req.Encoding)
	if err != nil {
		return nil, err
	}
	backend, err := NormalizeBackend(req.Backend)
	if err != nil {
		return nil, err
	}
	timeoutMS := req.TimeoutMS
	if timeoutMS <= 0 {
		timeoutMS = DefaultTimeoutMS
	}
	if timeoutMS < 500 {
		timeoutMS = 500
	}
	if timeoutMS > MaxTimeoutMS {
		timeoutMS = MaxTimeoutMS
	}
	args := map[string]any{
		"cmd":        []byte(preparedCmd),
		"timeout_ms": []byte(strconv.Itoa(timeoutMS)),
	}
	if cwd := strings.TrimSpace(req.Cwd); cwd != "" {
		args["cwd"] = []byte(cwd)
	}
	if preparedShell != "" {
		args["shell"] = []byte(preparedShell)
	}
	if strings.TrimSpace(req.Backend) != "" {
		args["backend"] = []byte(backend)
	}

	pluginTimeout := min(uint32(timeoutMS+4000), session.MaxTimeoutMS)

	resp, err := c.pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  PluginID,
		PluginVer: PluginVer,
		Payload:   c.payload,
		SHA256:    c.sha256,
		Entry:     c.entry,
		Args:      args,
		TimeoutMS: pluginTimeout,
	})
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		return nil, &Error{Code: resp.ErrorCode, Message: resp.ErrorMessage}
	}

	dur, _ := strconv.ParseInt(ntlv.ScalarString(resp.Data["duration_ms"]), 10, 64)
	if dur == 0 {
		dur = resp.DurationMS
	}
	truncated := ntlv.ScalarString(resp.Data["truncated"]) == "1" || ntlv.ScalarString(resp.Data["truncated"]) == "true"
	stdoutRaw, _ := ntlv.GetBytes(resp.Data, "stdout")
	stderrRaw, _ := ntlv.GetBytes(resp.Data, "stderr")
	pluginCharset := ntlv.ScalarString(resp.Data["charset"])
	stdoutText, stderrText, resolvedEncoding, decErr := DecodeOutput(
		stdoutRaw,
		stderrRaw,
		requestedEncoding,
		truncated,
		pluginCharset,
		req.HintCharset,
	)
	if decErr != nil {
		return nil, decErr
	}
	if ntlv.ScalarString(resp.Data["ok"]) != "1" {
		code := ntlv.ScalarString(resp.Data["error_code"])
		msg := ntlv.ScalarString(resp.Data["error_message"])
		if code == "exec_timeout" {
			return &ExecResponse{
				ExitCode:       124,
				Stdout:         stdoutText,
				Stderr:         stderrText,
				Cwd:            ntlv.ScalarString(resp.Data["cwd"]),
				Shell:          ntlv.ScalarString(resp.Data["shell"]),
				Backend:        ntlv.ScalarString(resp.Data["backend"]),
				FallbackReason: ntlv.ScalarString(resp.Data["fallback_reason"]),
				Encoding:       resolvedEncoding,
				DurationMS:     dur,
				Truncated:      truncated,
				TimedOut:       true,
			}, nil
		}
		if code == "" {
			code = "exec_failed"
		}
		return nil, &Error{Code: code, Message: msg}
	}

	exitCode, _ := strconv.Atoi(ntlv.ScalarString(resp.Data["exit_code"]))
	return &ExecResponse{
		ExitCode:       exitCode,
		Stdout:         stdoutText,
		Stderr:         stderrText,
		Cwd:            ntlv.ScalarString(resp.Data["cwd"]),
		Shell:          ntlv.ScalarString(resp.Data["shell"]),
		Backend:        ntlv.ScalarString(resp.Data["backend"]),
		FallbackReason: ntlv.ScalarString(resp.Data["fallback_reason"]),
		Encoding:       resolvedEncoding,
		DurationMS:     dur,
		Truncated:      truncated,
	}, nil
}
