package cmdexec

import (
	"errors"
	"strings"
	"testing"
)

func TestPrepareExecCommandTemplateAndCustomShell(t *testing.T) {
	tests := []struct {
		name        string
		cmd         string
		shell       string
		shellPath   string
		template    string
		wantCmd     string
		wantShell   string
		wantErrCode string
	}{
		{
			name:      "defaults unchanged",
			cmd:       "echo hi",
			shell:     "bash",
			wantCmd:   "echo hi",
			wantShell: "bash",
		},
		{
			name:      "template placeholder replaced",
			cmd:       "id",
			shell:     "sh",
			template:  "printf start; {{command}}; printf end",
			wantCmd:   "printf start; id; printf end",
			wantShell: "sh",
		},
		{
			name:     "template alias placeholder replaced",
			cmd:      "uname -a",
			template: "{{cmd}} 2>&1 | tee /tmp/noone.log",
			wantCmd:  "uname -a 2>&1 | tee /tmp/noone.log",
		},
		{
			name:      "custom shell path wraps command with quoting",
			cmd:       "echo hi",
			shellPath: "/bin/bash",
			wantCmd:   "'/bin/bash' -c 'echo hi'",
			wantShell: "sh",
		},
		{
			name:      "absolute shell alias accepted",
			cmd:       "echo hi",
			shell:     "/bin/sh",
			wantCmd:   "'/bin/sh' -c 'echo hi'",
			wantShell: "sh",
		},
		{
			name:      "template rendered before custom shell wraps it",
			cmd:       "echo hi",
			shell:     "bash",
			shellPath: "/bin/bash",
			template:  "{{command}} 2>&1",
			wantCmd:   "'/bin/bash' -c 'echo hi 2>&1'",
			wantShell: "sh",
		},
		{
			name:        "template without placeholder is rejected",
			cmd:         "id",
			template:    "printf start",
			wantErrCode: CodeInvalidCommandTemplate,
		},
		{
			name:        "relative shell path is rejected",
			cmd:         "id",
			shellPath:   "bin/bash",
			wantErrCode: CodeInvalidShellPath,
		},
		{
			name:        "shell path with newline is rejected",
			cmd:         "id",
			shellPath:   "/bin/bash\nwhoami",
			wantErrCode: CodeInvalidShellPath,
		},
		{
			name:      "standalone cd bypasses template and custom shell",
			cmd:       "cd /tmp",
			shell:     "bash",
			shellPath: "/bin/bash",
			template:  "echo {{command}}",
			wantCmd:   "cd /tmp",
			wantShell: "",
		},
		{
			name:      "cd chain is a regular command",
			cmd:       "cd /tmp && pwd",
			shellPath: "/bin/bash",
			template:  "{{command}} 2>&1",
			wantCmd:   "'/bin/bash' -c 'cd /tmp && pwd 2>&1'",
			wantShell: "sh",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotCmd, gotShell, err := PrepareExecCommand(tc.cmd, tc.shell, tc.shellPath, tc.template)
			if tc.wantErrCode != "" {
				var execErr *Error
				if !errors.As(err, &execErr) || execErr.Code != tc.wantErrCode {
					t.Fatalf("err = %v, want cmdexec code %q", err, tc.wantErrCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("PrepareExecCommand: %v", err)
			}
			if gotCmd != tc.wantCmd || gotShell != tc.wantShell {
				t.Fatalf("PrepareExecCommand = (%q, %q), want (%q, %q)", gotCmd, gotShell, tc.wantCmd, tc.wantShell)
			}
		})
	}
}

func TestValidateCommandTemplateAndShellPath(t *testing.T) {
	if err := ValidateCommandTemplate("  "); err != nil {
		t.Fatalf("blank template should be accepted as empty: %v", err)
	}
	if err := ValidateCommandTemplate("{{command}}"); err != nil {
		t.Fatalf("valid template rejected: %v", err)
	}
	if err := ValidateCommandTemplate(strings.Repeat("x", MaxCommandTemplateBytes+1)); err == nil {
		t.Fatal("oversized template should be rejected")
	}
	if err := ValidateCommandTemplate("echo {{command}}\x00"); err == nil {
		t.Fatal("NUL template should be rejected")
	}
	if err := ValidateShellPath("/bin/bash"); err != nil {
		t.Fatalf("valid shell path rejected: %v", err)
	}
	if err := ValidateShellPath("/"); err == nil {
		t.Fatal("root path should be rejected as a shell")
	}
	if err := ValidateShellPath("/bin/bash\r"); err == nil {
		t.Fatal("control character in shell path should be rejected")
	}
}

func TestExecClientForwardsTemplateAndShellPath(t *testing.T) {
	client, calls := newLocalNNEPExecServer(t, func(args map[string][]byte) map[string][]byte {
		return map[string][]byte{
			"ok":        []byte("1"),
			"exit_code": []byte("0"),
			"cwd":       []byte("/tmp"),
		}
	})
	if _, err := client.Exec(ExecRequest{
		Cmd:             "echo hello",
		Shell:           "bash",
		ShellPath:       "/bin/bash",
		CommandTemplate: "{{command}} 2>&1",
		Cwd:             "/tmp",
	}); err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("recorded %d calls, want 1", len(*calls))
	}
	got := (*calls)[0].args
	if string(got["cmd"]) != "'/bin/bash' -c 'echo hello 2>&1'" {
		t.Fatalf("forwarded cmd = %q, want templated + custom-shell wrapped command", got["cmd"])
	}
	if string(got["shell"]) != "sh" {
		t.Fatalf("forwarded shell = %q, want sh wrapper for custom shell path", got["shell"])
	}

	if _, err := client.Exec(ExecRequest{Cmd: "id", CommandTemplate: "no placeholder"}); err == nil {
		t.Fatal("invalid template should be rejected before remote call")
	}
	if len(*calls) != 1 {
		t.Fatalf("invalid template reached remote plugin: %d calls", len(*calls))
	}
}
