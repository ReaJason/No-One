package applog

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRotationVerbatimLoggingAndUncleanExitDetection(t *testing.T) {
	ws := t.TempDir()
	var stderrBuf bytes.Buffer

	// 1. First session writes raw log data verbatim and triggers size rotation.
	l1, err := Install(ws, Options{
		MaxBytes:     260,
		AlsoStderr:   true,
		CaptureCrash: false,
		Stderr:       &stderrBuf,
	})
	if err != nil {
		t.Fatalf("Install #1: %v", err)
	}
	if l1.PreviousUncleanExit() {
		t.Fatalf("fresh workspace should not report previous unclean exit")
	}

	log.Printf("startup token=noone_supersecretvalue12345 proxy=http://alice:hunter2@127.0.0.1:8080")
	// Trigger a single rotation exceeding 260 bytes while preserving the startup line in app.old.log.
	for i := range 3 {
		log.Printf("line-%d payload=%s", i, strings.Repeat("x", 45))
	}

	// Verify both active and rotated files exist with 0600 permissions and preserve full plaintext.
	curBytes, err := os.ReadFile(l1.LogPath())
	if err != nil {
		t.Fatalf("read app.log: %v", err)
	}
	oldBytes, err := os.ReadFile(l1.OldLogPath())
	if err != nil {
		t.Fatalf("read app.old.log: %v", err)
	}
	combined := string(oldBytes) + string(curBytes)
	for _, token := range []string{"noone_supersecretvalue12345", "http://alice:hunter2@127.0.0.1:8080"} {
		if !strings.Contains(combined, token) {
			t.Fatalf("expected verbatim value %q in log files, got:\n%s", token, combined)
		}
		if !strings.Contains(stderrBuf.String(), token) {
			t.Fatalf("expected verbatim value %q in stderr, got:\n%s", token, stderrBuf.String())
		}
	}
	if st, err := os.Stat(l1.LogPath()); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Fatalf("app.log mode = %o (err=%v), want 0600", st.Mode().Perm(), err)
	}

	// Simulate an unclean exit: leave .running marker behind without calling Close().
	markerPath := filepath.Join(ws, "logs", RunMarkerName)
	if _, err := os.Stat(markerPath); err != nil {
		t.Fatalf("expected run marker while active: %v", err)
	}
	// Restore standard logger manually before simulating next process start.
	log.SetOutput(l1.prevLogOut)
	_ = l1.file.Close()
	l1.file = nil
	l1.closed = true

	// 2. Next start must detect the stale marker and log a warning.
	l2, err := Install(ws, Options{
		MaxBytes:     DefaultMaxBytes,
		AlsoStderr:   false,
		CaptureCrash: false,
	})
	if err != nil {
		t.Fatalf("Install #2: %v", err)
	}
	if !l2.PreviousUncleanExit() {
		t.Fatalf("expected second start to detect unclean previous exit")
	}
	if err := l2.Close(); err != nil {
		t.Fatalf("Close #2: %v", err)
	}
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("expected run marker to be removed on clean Close, stat err=%v", err)
	}

	// 3. Third start after clean Close must NOT report unclean exit.
	l3, err := Install(ws, Options{
		MaxBytes:     DefaultMaxBytes,
		AlsoStderr:   false,
		CaptureCrash: false,
	})
	if err != nil {
		t.Fatalf("Install #3: %v", err)
	}
	defer func() { _ = l3.Close() }()
	if l3.PreviousUncleanExit() {
		t.Fatalf("clean shutdown should not trigger unclean exit detection on next start")
	}
}
