package fsmanager

import (
	"path/filepath"
	"strings"
	"testing"
)

func FuzzCheckAllowedRoots(f *testing.F) {
	f.Add("/sandbox/file.txt")
	f.Add("/sandbox/../etc/passwd")
	f.Add("/sandbox2/secret.txt")
	f.Add(`C:\sandbox\..\Windows\win.ini`)
	f.Add(`c:/sandbox/sub/file.txt`)
	f.Add("relative/file.txt")
	f.Add("")
	f.Add("/sandbox/\x00/../etc/passwd")

	posixRoots := []string{"/sandbox", "/var/www/app"}
	winRoots := []string{`C:\sandbox`}

	f.Fuzz(func(t *testing.T, target string) {
		if err := CheckAllowedRoots(target, posixRoots); err == nil {
			cleaned := cleanRemotePath(target)
			if !strings.HasPrefix(cleaned, "/") {
				t.Fatalf("CheckAllowedRoots accepted non-absolute POSIX path %q (clean=%q)", target, cleaned)
			}
			within := false
			for _, root := range posixRoots {
				if cleaned == root || strings.HasPrefix(cleaned, root+"/") {
					within = true
					break
				}
			}
			if !within {
				t.Fatalf("CheckAllowedRoots accepted out-of-bounds path %q (clean=%q)", target, cleaned)
			}
		}

		if err := CheckAllowedRoots(target, winRoots); err == nil {
			cleaned := strings.ToLower(cleanRemotePath(target))
			if cleaned != "c:/sandbox" && !strings.HasPrefix(cleaned, "c:/sandbox/") {
				t.Fatalf("CheckAllowedRoots accepted out-of-bounds Windows path %q (clean=%q)", target, cleaned)
			}
		}

		base := RemoteBaseName(target)
		if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `/\`) {
			t.Fatalf("RemoteBaseName(%q) returned unsafe base %q", target, base)
		}
	})
}

func FuzzEnsureWithinLocalDir(f *testing.F) {
	f.Add("report.txt")
	f.Add("nested/dir/file.bin")
	f.Add("../escaped.txt")
	f.Add("../../etc/passwd")
	f.Add("/tmp/absolute.txt")
	f.Add(`\windows\escape.txt`)
	f.Add(`C:\escape.txt`)
	f.Add(".")
	f.Add("")
	f.Add("a/b/../../../outside")

	baseDir := f.TempDir()
	realBase, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		realBase = baseDir
	}

	f.Fuzz(func(t *testing.T, dest string) {
		resolved, err := EnsureWithinLocalDir(baseDir, dest)
		if err != nil {
			return
		}
		rel, relErr := filepath.Rel(realBase, resolved)
		if relErr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			t.Fatalf("EnsureWithinLocalDir(%q, %q) escaped baseDir: resolved=%q rel=%q err=%v", baseDir, dest, resolved, rel, relErr)
		}
	})
}
