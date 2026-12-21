package cmdexec

import (
	"fmt"
	"strings"
)

const (
	// CodeOpsecBlocked is returned when OPSEC mode prevents a command from
	// reaching the target. The WebAPI maps it to 403 so it is treated as a
	// pre-execution rejection (no NO OPSEC response headers are emitted).
	CodeOpsecBlocked           = "opsec_blocked"
	CodeInvalidCommandTemplate = "invalid_command_template"
	CodeInvalidShellPath       = "invalid_shell_path"

	// CommandTemplatePlaceholder is replaced by the operator supplied command.
	CommandTemplatePlaceholder = "{{command}}"
	// CommandTemplateAliasPlaceholder is a shorter alias accepted for
	// convenience in saved templates.
	CommandTemplateAliasPlaceholder = "{{cmd}}"

	MaxCommandTemplateBytes = 8192
	MaxShellPathBytes       = 1024
)

// ValidateCommandTemplate validates an optional command wrapper template.
// Templates are passed through the selected shell like a regular command, so
// the operator authored template text is intentionally not escaped.
func ValidateCommandTemplate(template string) error {
	if strings.TrimSpace(template) == "" {
		return nil
	}
	if len(template) > MaxCommandTemplateBytes {
		return &Error{
			Code:    CodeInvalidCommandTemplate,
			Message: fmt.Sprintf("command_template exceeds %d bytes", MaxCommandTemplateBytes),
		}
	}
	if strings.ContainsRune(template, '\x00') {
		return &Error{Code: CodeInvalidCommandTemplate, Message: "command_template contains a NUL byte"}
	}
	if !strings.Contains(template, CommandTemplatePlaceholder) &&
		!strings.Contains(template, CommandTemplateAliasPlaceholder) {
		return &Error{
			Code:    CodeInvalidCommandTemplate,
			Message: "command_template must contain " + CommandTemplatePlaceholder,
		}
	}
	return nil
}

// RenderCommandTemplate substitutes the operator command for the supported
// placeholders. An empty/whitespace-only template leaves the command intact.
func RenderCommandTemplate(template, command string) (string, error) {
	if err := ValidateCommandTemplate(template); err != nil {
		return "", err
	}
	if strings.TrimSpace(template) == "" {
		return command, nil
	}
	rendered := strings.ReplaceAll(template, CommandTemplatePlaceholder, command)
	rendered = strings.ReplaceAll(rendered, CommandTemplateAliasPlaceholder, command)
	return rendered, nil
}

// ValidateShellPath validates an optional absolute POSIX shell executable path.
// Extra shell arguments are deliberately rejected: the path is quoted as one
// executable token and combined with "-c" by PrepareExecCommand.
func ValidateShellPath(path string) error {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return nil
	}
	if strings.ContainsRune(path, '\x00') || strings.ContainsAny(path, "\r\n") {
		return &Error{Code: CodeInvalidShellPath, Message: "shell_path contains a control character"}
	}
	if len(trimmed) > MaxShellPathBytes {
		return &Error{
			Code:    CodeInvalidShellPath,
			Message: fmt.Sprintf("shell_path exceeds %d bytes", MaxShellPathBytes),
		}
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return &Error{Code: CodeInvalidShellPath, Message: "shell_path contains a control character"}
		}
	}
	if !strings.HasPrefix(trimmed, "/") || trimmed == "/" {
		return &Error{
			Code:    CodeInvalidShellPath,
			Message: "shell_path must be an absolute POSIX executable path such as /bin/sh or /bin/bash",
		}
	}
	return nil
}

// ValidateCommandCustomization checks the optional command template and shell
// path without touching the target.
func ValidateCommandCustomization(req ExecRequest) error {
	if err := ValidateCommandTemplate(req.CommandTemplate); err != nil {
		return err
	}
	return ValidateShellPath(req.ShellPath)
}

// PrepareExecCommand returns the command and shell argument to send to the
// cmd.exec plugin. A custom shell path is invoked through the default POSIX
// shell with proper single-quote escaping, which keeps the plugin wire
// protocol unchanged across all language variants.
func PrepareExecCommand(cmd, shell, shellPath, template string) (string, string, error) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return "", "", &Error{Code: "invalid_command", Message: "command is required"}
	}
	shell = strings.TrimSpace(shell)
	shellPath = strings.TrimSpace(shellPath)
	if err := ValidateCommandTemplate(template); err != nil {
		return "", "", err
	}
	if shellPath == "" && strings.HasPrefix(shell, "/") {
		// Accept an absolute path directly in shell as a convenient alias.
		shellPath = shell
		shell = ""
	}
	if err := ValidateShellPath(shellPath); err != nil {
		return "", "", err
	}

	// Standalone cd is implemented inside every cmd.exec plugin and updates the
	// returned cwd. Wrapping it would execute cd in a subshell instead, so keep
	// this interactive bookkeeping command untouched.
	if isStandaloneCdCommand(cmd) {
		if shellPath != "" {
			// The builtin cd handler does not use the shell at all.
			shell = ""
		}
		return cmd, shell, nil
	}

	if strings.TrimSpace(template) != "" {
		rendered, err := RenderCommandTemplate(template, cmd)
		if err != nil {
			return "", "", err
		}
		cmd = rendered
	}
	if shellPath != "" {
		cmd = quotePOSIXWord(shellPath) + " -c " + quotePOSIXWord(cmd)
		shell = "sh"
	}
	return cmd, shell, nil
}

func isStandaloneCdCommand(cmd string) bool {
	if cmd == "cd" {
		return true
	}
	if !strings.HasPrefix(cmd, "cd ") {
		return false
	}
	return !strings.Contains(cmd, "&&") &&
		!strings.Contains(cmd, "||") &&
		!strings.Contains(cmd, ";") &&
		!strings.Contains(cmd, "|") &&
		!strings.Contains(cmd, "\n")
}

func quotePOSIXWord(value string) string {
	if value == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
