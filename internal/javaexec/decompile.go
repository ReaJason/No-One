package javaexec

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"noone/internal/javagen"
)

const (
	DecompileSchemaVersion  = "noone.decompile.v1"
	DefaultDecompileTimeout = 20 * time.Second
	MaxDecompileTimeout     = 60 * time.Second
	maxDecompileStdoutBytes = 16 * 1024 * 1024
	maxDecompileStderrBytes = 64 * 1024
	maxDecompileClasses     = 64
	maxDecompileTotalBytes  = 8 * 1024 * 1024
)

var decompileSem = make(chan struct{}, 2)

type DecompileClassInput struct {
	ClassName     string `json:"class_name"`
	ClassBytesB64 string `json:"class_bytes_b64"`
}

type DecompileRequest struct {
	PrimaryClassName string                `json:"primary_class_name"`
	Classes          []DecompileClassInput `json:"classes"`
}

type DecompileResponse struct {
	SchemaVersion string   `json:"schema_version"`
	OK            bool     `json:"ok"`
	ClassName     string   `json:"class_name"`
	Decompiler    string   `json:"decompiler"`
	SourceCode    string   `json:"source_code"`
	Warnings      []string `json:"warnings"`
	DurationMS    int64    `json:"duration_ms"`
	ErrorCode     string   `json:"error_code,omitempty"`
	ErrorMessage  string   `json:"error_message,omitempty"`
}

type resolvedJavaGenCLI struct {
	javaBin   string
	jarPath   string
	javaMajor int
}

func resolveJavaGenCLI() (resolvedJavaGenCLI, error) {
	st := javagen.DefaultRunner().Status()
	if st.Available && st.Dir != "" && st.JavaBin != "" {
		return resolvedJavaGenCLI{
			javaBin:   st.JavaBin,
			jarPath:   filepath.Join(st.Dir, "javagen-cli.jar"),
			javaMajor: st.JavaMajor,
		}, nil
	}

	if dir := findDevJavaGenDir(); dir != "" {
		javaBin, err := findJavaBinaryForDecompile(dir)
		if err == nil {
			return resolvedJavaGenCLI{
				javaBin:   javaBin,
				jarPath:   filepath.Join(dir, "javagen-cli.jar"),
				javaMajor: 0,
			}, nil
		}
	}

	reason := strings.TrimSpace(st.Reason)
	if reason == "" {
		reason = "javagen-cli runtime is unavailable"
	}
	return resolvedJavaGenCLI{}, &Error{
		Code:    "javagen_unavailable",
		Message: reason,
	}
}

func findDevJavaGenDir() string {
	if envDir := strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR")); envDir != "" {
		if isRegularFile(filepath.Join(envDir, "javagen-cli.jar")) {
			return envDir
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	cur := wd
	for range 8 {
		for _, rel := range []string{
			filepath.Join("build", "javagen"),
			filepath.Join("javagen-cli", "build", "javagen-dist"),
		} {
			cand := filepath.Join(cur, rel)
			if isRegularFile(filepath.Join(cand, "javagen-cli.jar")) {
				return cand
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return ""
}

func findJavaBinaryForDecompile(javagenDir string) (string, error) {
	exe := "java"
	if runtime.GOOS == "windows" {
		exe = "java.exe"
	}
	if configured := javagen.DefaultRunner().ConfiguredJavaPath(); configured != "" {
		if bin, err := javagen.ResolveJavaExecutable(configured); err == nil {
			return bin, nil
		}
	}
	bundled := filepath.Join(javagenDir, "jre", "bin", exe)
	if isRegularFile(bundled) {
		return bundled, nil
	}
	if javaHome := strings.TrimSpace(os.Getenv("JAVA_HOME")); javaHome != "" {
		cand := filepath.Join(javaHome, "bin", exe)
		if isRegularFile(cand) {
			return cand, nil
		}
	}
	if p, err := exec.LookPath(exe); err == nil && p != "" {
		return p, nil
	}
	return "", errors.New("no java binary found")
}

func isRegularFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func DecompileClasses(ctx context.Context, req DecompileRequest, timeout time.Duration) (*DecompileResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = DefaultDecompileTimeout
	}
	if timeout > MaxDecompileTimeout {
		timeout = MaxDecompileTimeout
	}

	primary := strings.TrimSpace(req.PrimaryClassName)
	if primary == "" {
		return nil, &Error{Code: "invalid_argument", Message: "primary_class_name is required"}
	}
	if len(req.Classes) == 0 {
		return nil, &Error{Code: "invalid_argument", Message: "classes must not be empty"}
	}
	if len(req.Classes) > maxDecompileClasses {
		return nil, &Error{Code: "invalid_argument", Message: fmt.Sprintf("classes count %d exceeds limit of %d", len(req.Classes), maxDecompileClasses)}
	}
	totalDecoded := 0
	for i, item := range req.Classes {
		if strings.TrimSpace(item.ClassName) == "" {
			return nil, &Error{Code: "invalid_argument", Message: fmt.Sprintf("classes[%d].class_name is required", i)}
		}
		raw, err := base64.StdEncoding.DecodeString(removeASCIISpace(item.ClassBytesB64))
		if err != nil || len(raw) < 8 {
			return nil, &Error{Code: "invalid_argument", Message: fmt.Sprintf("classes[%d] has invalid class_bytes_b64", i)}
		}
		totalDecoded += len(raw)
		if totalDecoded > maxDecompileTotalBytes {
			return nil, &Error{Code: "payload_too_large", Message: fmt.Sprintf("total class bytecode exceeds %d bytes", maxDecompileTotalBytes)}
		}
	}

	rt, err := resolveJavaGenCLI()
	if err != nil {
		return nil, err
	}

	select {
	case decompileSem <- struct{}{}:
		defer func() { <-decompileSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	reqBytes, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal decompile request: %w", err)
	}
	reqBytes = append(reqBytes, '\n')

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmdArgs := []string{
		"-XX:TieredStopAtLevel=1",
		"-XX:+UseSerialGC",
		"-Djava.awt.headless=true",
		"-Dfile.encoding=UTF-8",
		"-Dsun.stdout.encoding=UTF-8",
		"-Dsun.stderr.encoding=UTF-8",
		"-Dmemshell.plugins.dir=/nonexistent-noone-disabled",
		"-jar", rt.jarPath,
		"decompile",
	}

	cmd := exec.CommandContext(runCtx, rt.javaBin, cmdArgs...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = sanitizedDecompileEnv(os.Environ())
	cmd.Stdin = bytes.NewReader(reqBytes)

	var stdoutBuf, stderrBuf decompileLimitedBuf
	stdoutBuf.limit = maxDecompileStdoutBytes
	stderrBuf.limit = maxDecompileStderrBytes
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	if err := cmd.Run(); err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return nil, &Error{Code: "decompile_timeout", Message: fmt.Sprintf("javagen-cli decompile timed out after %s", timeout)}
		}
		if runCtx.Err() != nil {
			return nil, runCtx.Err()
		}
		errMsg := strings.TrimSpace(stderrBuf.String())
		if errMsg == "" {
			errMsg = err.Error()
		}
		return nil, &Error{Code: "decompile_failed", Message: "javagen-cli decompile failed: " + errMsg}
	}
	if stdoutBuf.overflow {
		return nil, &Error{Code: "decompile_failed", Message: fmt.Sprintf("javagen-cli decompile stdout exceeded %d bytes", maxDecompileStdoutBytes)}
	}

	var resp DecompileResponse
	if err := json.Unmarshal(bytes.TrimSpace(stdoutBuf.Bytes()), &resp); err != nil {
		return nil, &Error{Code: "decompile_failed", Message: "decode javagen-cli decompile response: " + err.Error()}
	}
	if resp.Warnings == nil {
		resp.Warnings = []string{}
	}
	if !resp.OK {
		code := strings.TrimSpace(resp.ErrorCode)
		if code == "" {
			code = "decompile_failed"
		}
		msg := strings.TrimSpace(resp.ErrorMessage)
		if msg == "" {
			msg = code
		}
		return &resp, &Error{Code: code, Message: msg}
	}
	return &resp, nil
}

func sanitizedDecompileEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(key, "MEMSHELL_PLUGINS_DIR") {
			continue
		}
		out = append(out, entry)
	}
	return out
}

type decompileLimitedBuf struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *decompileLimitedBuf) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.limit {
		b.overflow = true
		rem := b.limit - b.buf.Len()
		if rem > 0 {
			b.buf.Write(p[:rem])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *decompileLimitedBuf) Bytes() []byte  { return b.buf.Bytes() }
func (b *decompileLimitedBuf) String() string { return b.buf.String() }
