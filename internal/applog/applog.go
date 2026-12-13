// Package applog provides persistent, size-rotated, redacted logging and Go
// runtime crash-stack capture for NoOne Desktop and headless processes.
//
// When launched from macOS Finder or Dock, stderr is detached so standard log
// output and panic traces are otherwise lost. applog writes into
// <workspace>/logs/app.log (rotated once at 5 MiB to app.old.log), binds
// debug.SetCrashOutput to persist fatal stacks, detects unclean exits from the
// previous run, and redacts credentials before bytes touch disk.
package applog

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

const (
	FileName        = "app.log"
	OldFileName     = "app.old.log"
	RunMarkerName   = ".running"
	DefaultMaxBytes = 5 << 20 // 5 MiB
)

// Options controls persistent logger behavior.
type Options struct {
	MaxBytes     int64
	AlsoStderr   bool
	CaptureCrash bool
	Stderr       io.Writer // Optional override for testing; defaults to os.Stderr.
}

// Logger manages the rotated log file, crash output binding, and clean-exit marker.
type Logger struct {
	mu              sync.Mutex
	dir             string
	logPath         string
	oldPath         string
	markerPath      string
	maxBytes        int64
	alsoStderr      bool
	stderr          io.Writer
	captureCrash    bool
	file            *os.File
	size            int64
	prevLogOut      io.Writer
	closed          bool
	previousUnclean bool
	previousMarker  string
}

var (
	redactOnce    sync.Once
	reBearer      *regexp.Regexp
	reNoOneToken  *regexp.Regexp
	reTokenHeader *regexp.Regexp
	reSecretField *regexp.Regexp
	reURLUserinfo *regexp.Regexp
)

func initRedactPatterns() {
	redactOnce.Do(func() {
		reBearer = regexp.MustCompile(`(?i)\b(Bearer\s+)([A-Za-z0-9._~+/=-]{8,})`)
		reNoOneToken = regexp.MustCompile(`\bnoone_[A-Za-z0-9_-]{8,}\b`)
		reTokenHeader = regexp.MustCompile(`(?i)(X-NoOne-Token\s*[:=]\s*)([^\s,;"]+)`)
		reSecretField = regexp.MustCompile(`(?i)((?:psk_hex|psk|session_token|mcp_token|token|password|proxy_pass|secret)["']?\s*[:=]\s*["']?)([A-Fa-f0-9]{32,}|[^\s,"'&;]{8,})`)
		reURLUserinfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^\s/@:]+:[^\s/@]+)@`)
	})
}

// Redact scrubs bearer tokens, NoOne MCP/session tokens, PSK/password fields,
// and URL-embedded credentials before log bytes are persisted.
func Redact(s string) string {
	initRedactPatterns()
	s = reBearer.ReplaceAllString(s, "${1}[REDACTED]")
	s = reNoOneToken.ReplaceAllString(s, "noone_[REDACTED]")
	s = reTokenHeader.ReplaceAllString(s, "${1}[REDACTED]")
	s = reSecretField.ReplaceAllString(s, "${1}[REDACTED]")
	s = reURLUserinfo.ReplaceAllString(s, "${1}[REDACTED]@")
	return s
}

// Install initializes persistent logging inside <workspaceDir>/logs and
// redirects the standard library log package output through it.
func Install(workspaceDir string, opts Options) (*Logger, error) {
	if strings.TrimSpace(workspaceDir) == "" {
		return nil, fmt.Errorf("applog: empty workspace directory")
	}
	dir := filepath.Join(workspaceDir, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("applog: create logs dir: %w", err)
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	logPath := filepath.Join(dir, FileName)
	oldPath := filepath.Join(dir, OldFileName)
	markerPath := filepath.Join(dir, RunMarkerName)

	var prevUnclean bool
	var prevMarker string
	if raw, err := os.ReadFile(markerPath); err == nil {
		prevUnclean = true
		prevMarker = strings.TrimSpace(string(raw))
	}

	f, size, err := openLogFile(logPath)
	if err != nil {
		return nil, fmt.Errorf("applog: open %s: %w", logPath, err)
	}

	l := &Logger{
		dir:             dir,
		logPath:         logPath,
		oldPath:         oldPath,
		markerPath:      markerPath,
		maxBytes:        maxBytes,
		alsoStderr:      opts.AlsoStderr,
		stderr:          stderr,
		captureCrash:    opts.CaptureCrash,
		file:            f,
		size:            size,
		prevLogOut:      log.Writer(),
		previousUnclean: prevUnclean,
		previousMarker:  prevMarker,
	}

	if l.captureCrash {
		_ = debug.SetCrashOutput(f, debug.CrashOptions{})
	}

	markerContent := fmt.Sprintf("pid=%d started_at=%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339))
	_ = os.WriteFile(markerPath, []byte(markerContent), 0o600)

	log.SetOutput(l)

	if prevUnclean {
		log.Printf("applog: previous session did not exit cleanly (%s); inspect preceding log entries for crash details", prevMarker)
	}
	return l, nil
}

func openLogFile(path string) (*os.File, int64, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, 0, err
	}
	var sz int64
	if st, err := f.Stat(); err == nil {
		sz = st.Size()
	}
	return f, sz, nil
}

// LogPath returns the active log file path.
func (l *Logger) LogPath() string { return l.logPath }

// OldLogPath returns the rotated backup log file path.
func (l *Logger) OldLogPath() string { return l.oldPath }

// PreviousUncleanExit reports whether the previous run left a stale run marker.
func (l *Logger) PreviousUncleanExit() bool { return l.previousUnclean }

// Write redacts p, rotates app.log -> app.old.log when the size threshold is
// reached, and mirrors output to stderr when configured.
func (l *Logger) Write(p []byte) (int, error) {
	redacted := []byte(Redact(string(p)))

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.alsoStderr && l.stderr != nil {
		_, _ = l.stderr.Write(redacted)
	}
	if l.closed || l.file == nil {
		return len(p), nil
	}
	if l.size > 0 && l.size+int64(len(redacted)) > l.maxBytes {
		if err := l.rotateLocked(); err != nil {
			return len(p), err
		}
	}
	n, err := l.file.Write(redacted)
	l.size += int64(n)
	if err != nil {
		return len(p), err
	}
	return len(p), nil
}

func (l *Logger) rotateLocked() error {
	if l.captureCrash {
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
	}
	_ = l.file.Close()
	l.file = nil

	_ = os.Remove(l.oldPath)
	if err := os.Rename(l.logPath, l.oldPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	f, sz, err := openLogFile(l.logPath)
	if err != nil {
		return err
	}
	l.file = f
	l.size = sz
	if l.captureCrash {
		_ = debug.SetCrashOutput(f, debug.CrashOptions{})
	}
	return nil
}

// Close marks a clean shutdown, detaches crash output, restores the standard
// logger writer, and closes the log file.
func (l *Logger) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true

	if l.captureCrash {
		_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
	}
	if l.prevLogOut != nil {
		log.SetOutput(l.prevLogOut)
	}
	_ = os.Remove(l.markerPath)
	if l.file != nil {
		err := l.file.Close()
		l.file = nil
		return err
	}
	return nil
}
