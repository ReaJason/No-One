package cmdexec

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
)

type recordedExecCall struct {
	args      map[string][]byte
	timeoutMS string
}

func newLocalNNEPExecServer(
	t *testing.T,
	handler func(args map[string][]byte) map[string][]byte,
) (*Client, *[]recordedExecCall) {
	t.Helper()
	var calls []recordedExecCall
	_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x42}, 32), func(_ context.Context, request map[string]any) map[string]any {
		args, ok := request["args"].(map[string]any)
		if !ok {
			return map[string]any{"status": "error", "error_code": "invalid_args"}
		}
		legacyArgs := make(map[string][]byte, len(args))
		for key, value := range args {
			legacyArgs[key] = []byte(ntlv.ScalarString(value))
		}
		calls = append(calls, recordedExecCall{
			args:      legacyArgs,
			timeoutMS: ntlv.ScalarString(request["timeout_ms"]),
		})
		rawResult := handler(legacyArgs)
		result := make(map[string]any, len(rawResult))
		for key, value := range rawResult {
			result[key] = value
		}
		return map[string]any{
			"status": "ok", "runtime": "node", "cache_mode": "vm_context",
			"duration_ms": int64(12), "data": result,
		}
	})
	return NewClient(sess, []byte("cmd-exec-plugin-bytes"), ""), &calls
}

func TestExecRejectsEmptyCommand(t *testing.T) {
	client := NewClient(nil, nil, "")
	_, err := client.Exec(ExecRequest{})
	if execErr, ok := errors.AsType[*Error](err); !ok || execErr.Code != "invalid_command" {
		t.Fatalf("error = %v, want invalid_command", err)
	}
}

func TestExecIntegrationSuccessNonZeroAndPassthrough(t *testing.T) {
	client, calls := newLocalNNEPExecServer(t, func(args map[string][]byte) map[string][]byte {
		if string(args["cmd"]) == "fail-cmd" {
			return map[string][]byte{
				"ok":          []byte("1"),
				"exit_code":   []byte("2"),
				"stdout":      []byte("partial"),
				"stderr":      []byte("boom"),
				"cwd":         args["cwd"],
				"shell":       []byte("sh"),
				"backend":     []byte("sh"),
				"duration_ms": []byte("45"),
				"truncated":   []byte("0"),
			}
		}
		return map[string][]byte{
			"ok":          []byte("1"),
			"exit_code":   []byte("0"),
			"stdout":      []byte("hello-world\n"),
			"stderr":      []byte(""),
			"cwd":         args["cwd"],
			"shell":       args["shell"],
			"backend":     args["shell"],
			"duration_ms": []byte("18"),
			"truncated":   []byte("0"),
		}
	})

	resp, err := client.Exec(ExecRequest{
		Cmd:       "  echo hello-world  ",
		Cwd:       "/srv/app",
		Shell:     "bash",
		TimeoutMS: 5000,
	})
	if err != nil {
		t.Fatalf("Exec success: %v", err)
	}
	if resp.ExitCode != 0 || resp.Stdout != "hello-world\n" || resp.Cwd != "/srv/app" || resp.Shell != "bash" || resp.Backend != "bash" || resp.DurationMS != 18 || resp.Truncated || resp.TimedOut {
		t.Fatalf("unexpected ExecResponse: %+v", resp)
	}
	if len(*calls) != 1 || string((*calls)[0].args["cmd"]) != "echo hello-world" || string((*calls)[0].args["cwd"]) != "/srv/app" || string((*calls)[0].args["shell"]) != "bash" || string((*calls)[0].args["timeout_ms"]) != "5000" {
		t.Fatalf("unexpected forwarded args: %+v", (*calls)[0].args)
	}

	failResp, err := client.Exec(ExecRequest{Cmd: "fail-cmd", Cwd: "/tmp"})
	if err != nil {
		t.Fatalf("Exec non-zero exit: %v", err)
	}
	if failResp.ExitCode != 2 || failResp.Stderr != "boom" || failResp.Stdout != "partial" || failResp.Shell != "sh" {
		t.Fatalf("unexpected non-zero response: %+v", failResp)
	}
}

func TestExecTimeoutClamping(t *testing.T) {
	client, calls := newLocalNNEPExecServer(t, func(args map[string][]byte) map[string][]byte {
		return map[string][]byte{
			"ok":        []byte("1"),
			"exit_code": []byte("0"),
		}
	})

	cases := []struct {
		input int
		want  string
	}{
		{0, "10000"},
		{-100, "10000"},
		{100, "500"},
		{500, "500"},
		{25000, "25000"},
		{999999, "25000"},
	}
	for _, tc := range cases {
		if _, err := client.Exec(ExecRequest{Cmd: "id", TimeoutMS: tc.input}); err != nil {
			t.Fatalf("Exec(timeout=%d): %v", tc.input, err)
		}
		got := string((*calls)[len(*calls)-1].args["timeout_ms"])
		if got != tc.want {
			t.Errorf("timeout %d clamped to %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestExecTimeoutAndPluginErrorMapping(t *testing.T) {
	client, _ := newLocalNNEPExecServer(t, func(args map[string][]byte) map[string][]byte {
		switch string(args["cmd"]) {
		case "slow":
			return map[string][]byte{
				"ok":            []byte("0"),
				"error_code":    []byte("exec_timeout"),
				"error_message": []byte("command timed out"),
				"stdout":        []byte("partial-stdout"),
				"stderr":        []byte("partial-stderr"),
				"cwd":           []byte("/work"),
				"shell":         []byte("sh"),
				"backend":       []byte("sh"),
				"duration_ms":   []byte("5000"),
				"truncated":     []byte("1"),
			}
		case "disabled":
			return map[string][]byte{
				"ok":            []byte("0"),
				"error_code":    []byte("exec_disabled"),
				"error_message": []byte("shell execution disabled"),
			}
		case "unsupported":
			return map[string][]byte{
				"ok":            []byte("0"),
				"error_code":    []byte("unsupported_runtime"),
				"error_message": []byte("asp unsupported"),
			}
		default:
			return map[string][]byte{
				"ok": []byte("0"),
			}
		}
	})

	timedOut, err := client.Exec(ExecRequest{Cmd: "slow", TimeoutMS: 5000})
	if err != nil {
		t.Fatalf("exec_timeout should return ExecResponse with TimedOut=true, got err=%v", err)
	}
	if !timedOut.TimedOut || timedOut.ExitCode != 124 || !timedOut.Truncated || timedOut.Stdout != "partial-stdout" || timedOut.Stderr != "partial-stderr" || timedOut.Cwd != "/work" || timedOut.Shell != "sh" {
		t.Fatalf("unexpected timeout ExecResponse: %+v", timedOut)
	}

	for _, tc := range []struct {
		cmd      string
		wantCode string
	}{
		{"disabled", "exec_disabled"},
		{"unsupported", "unsupported_runtime"},
		{"unknown", "exec_failed"},
	} {
		_, err := client.Exec(ExecRequest{Cmd: tc.cmd})
		if execErr, ok := errors.AsType[*Error](err); !ok || execErr.Code != tc.wantCode {
			t.Errorf("cmd=%q: err=%v, want code %q", tc.cmd, err, tc.wantCode)
		}
	}
}

func TestExecBackendSelectionAndFallbackReason(t *testing.T) {
	client, calls := newLocalNNEPExecServer(t, func(args map[string][]byte) map[string][]byte {
		return map[string][]byte{
			"ok":              []byte("1"),
			"exit_code":       []byte("0"),
			"stdout":          []byte("ok\n"),
			"backend":         []byte("fork_and_exec"),
			"fallback_reason": []byte("process_builder_blocked"),
		}
	})

	resp, err := client.Exec(ExecRequest{
		Cmd:     "id",
		Backend: "Fork-And-Exec",
	})
	if err != nil {
		t.Fatalf("Exec with backend: %v", err)
	}
	if resp.Backend != "fork_and_exec" || resp.FallbackReason != "process_builder_blocked" {
		t.Fatalf("unexpected ExecResponse backend/fallback: %+v", resp)
	}
	if got := string((*calls)[0].args["backend"]); got != BackendForkAndExec {
		t.Fatalf("forwarded backend = %q, want %q", got, BackendForkAndExec)
	}

	if _, err := client.Exec(ExecRequest{Cmd: "id", Backend: "unknown_backend"}); err == nil {
		t.Fatal("expected invalid_backend error")
	} else {
		if execErr, ok := errors.AsType[*Error](err); !ok || execErr.Code != "invalid_backend" {
			t.Fatalf("err = %v, want invalid_backend", err)
		}
	}
}
