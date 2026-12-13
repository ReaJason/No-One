package cmdexec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"noone/internal/nnep"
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
	psk := bytes.Repeat([]byte{0x42}, nnep.KeySize)
	keys, err := nnep.DeriveKeys(psk)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	var calls []recordedExecCall
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, reqKV, err := nnep.UnpackFrame(keys, false, raw, uint32(time.Now().Unix()))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var args map[string][]byte
		if len(reqKV["args"]) > 0 {
			args, err = nnep.DecodeKV(reqKV["args"])
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		calls = append(calls, recordedExecCall{
			args:      args,
			timeoutMS: string(reqKV["timeout_ms"]),
		})
		resKV := handler(args)
		resBytes, err := nnep.EncodeKV(resKV)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		wire, err := nnep.PackFrame(keys, true, map[string][]byte{
			"status":      []byte("ok"),
			"runtime":     []byte("node"),
			"cache_mode":  []byte(nnep.CacheModeVMContext),
			"duration_ms": []byte("12"),
			"result":      resBytes,
		}, uint32(time.Now().Unix()), nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(wire)
	}))
	t.Cleanup(ts.Close)

	tr, err := nnep.NewHTTPTransport(context.Background(), nnep.HTTPTransportOptions{
		Endpoint: ts.URL,
		Timeout:  5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewHTTPTransport: %v", err)
	}
	pc := nnep.NewPluginClient(keys, tr)
	return NewClient(pc, []byte("cmd-exec-plugin-bytes"), ""), &calls
}

func TestExecRejectsEmptyCommand(t *testing.T) {
	client := NewClient(nil, nil, "")
	_, err := client.Exec(ExecRequest{})
	var execErr *Error
	if !errors.As(err, &execErr) || execErr.Code != "invalid_command" {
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
	if resp.ExitCode != 0 || resp.Stdout != "hello-world\n" || resp.Cwd != "/srv/app" || resp.Backend != "bash" || resp.DurationMS != 18 || resp.Truncated || resp.TimedOut {
		t.Fatalf("unexpected ExecResponse: %+v", resp)
	}
	if len(*calls) != 1 || string((*calls)[0].args["cmd"]) != "echo hello-world" || string((*calls)[0].args["cwd"]) != "/srv/app" || string((*calls)[0].args["shell"]) != "bash" || string((*calls)[0].args["timeout_ms"]) != "5000" {
		t.Fatalf("unexpected forwarded args: %+v", (*calls)[0].args)
	}

	failResp, err := client.Exec(ExecRequest{Cmd: "fail-cmd", Cwd: "/tmp"})
	if err != nil {
		t.Fatalf("Exec non-zero exit: %v", err)
	}
	if failResp.ExitCode != 2 || failResp.Stderr != "boom" || failResp.Stdout != "partial" {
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
	if !timedOut.TimedOut || timedOut.ExitCode != 124 || !timedOut.Truncated || timedOut.Stdout != "partial-stdout" || timedOut.Stderr != "partial-stderr" || timedOut.Cwd != "/work" {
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
		var execErr *Error
		if !errors.As(err, &execErr) || execErr.Code != tc.wantCode {
			t.Errorf("cmd=%q: err=%v, want code %q", tc.cmd, err, tc.wantCode)
		}
	}
}
