package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteAndCopyFileAtomicallyReplaceAndPreserveOnFailure(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "target.bin")
	if err := writeFileAtomically(dest, []byte("initial-payload")); err != nil {
		t.Fatalf("writeFileAtomically initial: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, []byte("initial-payload")) {
		t.Fatalf("initial content = %q err=%v", got, err)
	}

	src := filepath.Join(dir, "source.bin")
	if err := os.WriteFile(src, []byte("copied-payload"), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}
	if err := copyFileAtomically(src, dest); err != nil {
		t.Fatalf("copyFileAtomically: %v", err)
	}
	got, err = os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, []byte("copied-payload")) {
		t.Fatalf("copied content = %q err=%v", got, err)
	}

	// Destination is an existing directory: atomic rename must fail without corrupting anything or leaking temp files.
	dirDest := filepath.Join(dir, "existing-dir")
	if err := os.Mkdir(dirDest, 0o700); err != nil {
		t.Fatalf("mkdir dirDest: %v", err)
	}
	if err := writeFileAtomically(dirDest, []byte("should-fail")); err == nil {
		t.Fatal("expected writeFileAtomically onto directory to fail")
	}
	if err := copyFileAtomically(src, dirDest); err == nil {
		t.Fatal("expected copyFileAtomically onto directory to fail")
	}

	// Read-only parent directory: temp file creation fails, existing file must stay intact instead of truncating.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		roDir := filepath.Join(dir, "readonly")
		if err := os.Mkdir(roDir, 0o700); err != nil {
			t.Fatalf("mkdir roDir: %v", err)
		}
		roFile := filepath.Join(roDir, "protected.txt")
		if err := os.WriteFile(roFile, []byte("keep-intact"), 0o600); err != nil {
			t.Fatalf("write roFile: %v", err)
		}
		if err := os.Chmod(roDir, 0o500); err != nil {
			t.Fatalf("chmod roDir: %v", err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o700) })

		if err := writeFileAtomically(roFile, []byte("overwrite-attempt")); err == nil {
			t.Fatal("expected writeFileAtomically in read-only dir to fail")
		}
		if err := copyFileAtomically(src, roFile); err == nil {
			t.Fatal("expected copyFileAtomically in read-only dir to fail")
		}
		intact, err := os.ReadFile(roFile)
		if err != nil || !bytes.Equal(intact, []byte("keep-intact")) {
			t.Fatalf("protected file altered after failed save: %q err=%v", intact, err)
		}
	}

	leftovers, err := filepath.Glob(filepath.Join(dir, ".noone-save-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("temp save files leaked: %v err=%v", leftovers, err)
	}
}
