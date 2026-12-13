package cmdexec

import (
	"context"
	"strconv"
	"strings"
	"time"

	"noone/internal/nnep"
)

const (
	PluginID         = "cmd.exec"
	PluginVer        = "1.0.0"
	DefaultTimeoutMS = 10000
	MaxTimeoutMS     = 25000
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

type ExecRequest struct {
	Cmd       string `json:"cmd"`
	Cwd       string `json:"cwd,omitempty"`
	Shell     string `json:"shell,omitempty"` // auto | sh | bash | cmd | powershell
	TimeoutMS int    `json:"timeout_ms,omitempty"`
}

type ExecResponse struct {
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Cwd        string `json:"cwd"`
	Backend    string `json:"backend"`
	DurationMS int64  `json:"duration_ms"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out,omitempty"`
}

// Client invokes cmd.exec v1.0.0 over an nnep.PluginClient.
type Client struct {
	pc      *nnep.PluginClient
	payload []byte
	sha256  []byte
	entry   string
}

func NewClient(pc *nnep.PluginClient, payload []byte, entry string) *Client {
	return &Client{
		pc:      pc,
		payload: payload,
		sha256:  nnep.ComputePluginSHA256(payload),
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
	args := map[string][]byte{
		"cmd":        []byte(cmd),
		"timeout_ms": []byte(strconv.Itoa(timeoutMS)),
	}
	if cwd := strings.TrimSpace(req.Cwd); cwd != "" {
		args["cwd"] = []byte(cwd)
	}
	if sh := strings.TrimSpace(req.Shell); sh != "" {
		args["shell"] = []byte(sh)
	}

	pluginTimeout := uint32(timeoutMS + 4000)
	if pluginTimeout > nnep.MaxTimeoutMS {
		pluginTimeout = nnep.MaxTimeoutMS
	}

	resp, err := c.pc.InvokePluginContext(ctx, nnep.PluginExecRequest{
		PluginID:  PluginID,
		PluginVer: PluginVer,
		Payload:   c.payload,
		SHA256:    c.sha256,
		Entry:     c.entry,
		Args:      args,
		TimeoutMS: pluginTimeout,
	}, uint32(time.Now().Unix()))
	if err != nil {
		return nil, err
	}

	dur, _ := strconv.ParseInt(string(resp.Result["duration_ms"]), 10, 64)
	if dur == 0 {
		dur = resp.DurationMS
	}
	truncated := string(resp.Result["truncated"]) == "1"

	if string(resp.Result["ok"]) != "1" {
		code := string(resp.Result["error_code"])
		msg := string(resp.Result["error_message"])
		if code == "exec_timeout" {
			return &ExecResponse{
				ExitCode:   124,
				Stdout:     string(resp.Result["stdout"]),
				Stderr:     string(resp.Result["stderr"]),
				Cwd:        string(resp.Result["cwd"]),
				Backend:    string(resp.Result["backend"]),
				DurationMS: dur,
				Truncated:  truncated,
				TimedOut:   true,
			}, nil
		}
		if code == "" {
			code = "exec_failed"
		}
		return nil, &Error{Code: code, Message: msg}
	}

	exitCode, _ := strconv.Atoi(string(resp.Result["exit_code"]))
	return &ExecResponse{
		ExitCode:   exitCode,
		Stdout:     string(resp.Result["stdout"]),
		Stderr:     string(resp.Result["stderr"]),
		Cwd:        string(resp.Result["cwd"]),
		Backend:    string(resp.Result["backend"]),
		DurationMS: dur,
		Truncated:  truncated,
	}, nil
}
