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

func TestRedactSensitiveValues(t *testing.T) {
	cases := []struct {
		name   string
		in     string
		secret string
	}{
		{
			name:   "bearer token",
			in:     "auth failed: Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
			secret: "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9",
		},
		{
			name:   "noone mcp key",
			in:     "rejected key noone_abc123456789xyz from client",
			secret: "noone_abc123456789xyz",
		},
		{
			name:   "session header",
			in:     "header X-NoOne-Token: deadbeefcafebabe0011223344556677",
			secret: "deadbeefcafebabe0011223344556677",
		},
		{
			name:   "psk_hex json field",
			in:     `{"psk_hex":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}`,
			secret: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		},
		{
			name:   "proxy url userinfo",
			in:     "dial proxy socks5://admin:Sup3rS3cret!@127.0.0.1:1080 failed",
			secret: "Sup3rS3cret!",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Redact(tc.in)
			if strings.Contains(out, tc.secret) {
				t.Fatalf("Redact leaked %q in %q", tc.secret, out)
			}
			if !strings.Contains(out, "[REDACTED]") {
				t.Fatalf("expected [REDACTED] marker in %q", out)
			}
		})
	}
}

func TestRotationRedactionAndUncleanExitDetection(t *testing.T) {
	ws := t.TempDir()
	var stderrBuf bytes.Buffer

	// 1. First session writes redacted data and triggers size rotation.
	l1, err := Install(ws, Options{
		MaxBytes:     200,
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
	// Trigger rotation with several lines exceeding 200 bytes.
	for i := 0; i < 6; i++ {
		log.Printf("line-%d payload=%s", i, strings.Repeat("x", 45))
	}

	// Verify both active and rotated files exist with 0600 permissions and no leaked secrets.
	curBytes, err := os.ReadFile(l1.LogPath())
	if err != nil {
		t.Fatalf("read app.log: %v", err)
	}
	oldBytes, err := os.ReadFile(l1.OldLogPath())
	if err != nil {
		t.Fatalf("read app.old.log: %v", err)
	}
	combined := string(oldBytes) + string(curBytes) + stderrBuf.String()
	for _, secret := range []string{"noone_supersecretvalue12345", "hunter2"} {
		if strings.Contains(combined, secret) {
			t.Fatalf("secret %q leaked into logs/stderr", secret)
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
