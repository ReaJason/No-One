package pathguard_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/pathguard"
)

func TestCheckAllowedRootsPOSIXWindowsAndUNC(t *testing.T) {
	if err := pathguard.CheckAllowedRoots("relative/ok.txt", nil); err != nil {
		t.Fatalf("empty allowedRoots must allow any path, got %v", err)
	}

	// 1. POSIX absolute containment
	posixRoots := []string{"/sandbox", "/var/www/app"}
	for _, allowed := range []string{
		"/sandbox",
		"/sandbox/",
		"/sandbox/file.txt",
		"/sandbox/sub/../file.txt",
		"/var/www/app/index.php",
	} {
		if err := pathguard.CheckAllowedRoots(allowed, posixRoots); err != nil {
			t.Errorf("POSIX CheckAllowedRoots(%q) = %v, want nil", allowed, err)
		}
	}
	for _, denied := range []string{
		"",
		"   ",
		"sandbox/file.txt",
		"./sandbox/file.txt",
		"/sandbox2/file.txt",
		"/SANDBOX/file.txt",
		"/sandbox/../etc/passwd",
		`/sandbox\escaped.txt`,
		`/sandbox/sub\..\..\outside`,
		"/sandbox/nul\x00byte.txt",
		"/sandbox/ctrl\nline.txt",
		`\\.\PhysicalDrive0`,
	} {
		err := pathguard.CheckAllowedRoots(denied, posixRoots)
		if !errors.Is(err, pathguard.ErrViolation) {
			t.Errorf("POSIX CheckAllowedRoots(%q) = %v, want ErrViolation", denied, err)
		}
	}

	// 2. Windows drive-rooted containment + drive-relative rejection + Win32 hazards
	winRoots := []string{`C:\sandbox`}
	for _, allowed := range []string{
		`C:\sandbox`,
		`c:\SANDBOX\sub\report.bin`,
		`C:/sandbox/sub/report.bin`,
		`\\?\C:\sandbox\sub\report.bin`,
	} {
		if err := pathguard.CheckAllowedRoots(allowed, winRoots); err != nil {
			t.Errorf("WinDrive CheckAllowedRoots(%q) = %v, want nil", allowed, err)
		}
	}
	for _, denied := range []string{
		`C:`,
		`C:sandbox`,
		`C:sandbox\file.txt`,
		`c:../secret.txt`,
		`C:\sandbox2\file.txt`,
		`D:\sandbox\file.txt`,
		`C:\sandbox\..\Windows\win.ini`,
		`\\?\C:\sandbox\..\Windows\win.ini`,
		`\\.\C:\sandbox\file.txt`,
		`\\?\GLOBALROOT\Device\HarddiskVolume1\sandbox\file.txt`,
		`C:\sandbox\file.txt:$DATA`,
		`C:\sandbox\trailing.`,
		`C:\sandbox\trailing `,
		`C:\sandbox\CON`,
		`C:\sandbox\con.txt`,
		`C:\sandbox\COM1.tar.gz`,
		`C:\sandbox\LPT9`,
		`C:\CON\..\sandbox\file.txt`,
		`C:\a:$DATA\..\sandbox\file.txt`,
		"C:\\sandbox\\bad\x00.txt",
		"C:\\sandbox\\bad\x1f.txt",
	} {
		err := pathguard.CheckAllowedRoots(denied, winRoots)
		if !errors.Is(err, pathguard.ErrViolation) {
			t.Errorf("WinDrive CheckAllowedRoots(%q) = %v, want ErrViolation", denied, err)
		}
	}

	// 3. Windows UNC share containment + cross-share traversal prevention
	uncRoots := []string{`\\Server\Share\dir`}
	for _, allowed := range []string{
		`\\server\share\dir`,
		`\\SERVER\SHARE\DIR\sub\a.dll`,
		`//server/share/dir/sub/a.dll`,
		`\\?\UNC\server\share\dir\sub\a.dll`,
	} {
		if err := pathguard.CheckAllowedRoots(allowed, uncRoots); err != nil {
			t.Errorf("UNC CheckAllowedRoots(%q) = %v, want nil", allowed, err)
		}
	}
	for _, denied := range []string{
		`\\server\share`,
		`\\server\share\dir2\a.dll`,
		`\\server\share\dir\..\..\extra\a.dll`,
		`\\server\extra\dir\a.dll`,
		`\\extrasrv\share\dir\a.dll`,
		`\\\server\share\dir\a.dll`,
		`\\?\UNC\server\share\dir\..\extra`,
		`\\server\share\dir\file.txt:$DATA`,
		`\\server\share\dir\AUX.log`,
	} {
		err := pathguard.CheckAllowedRoots(denied, uncRoots)
		if !errors.Is(err, pathguard.ErrViolation) {
			t.Errorf("UNC CheckAllowedRoots(%q) = %v, want ErrViolation", denied, err)
		}
	}

	// Share-level UNC root must reject .. across share boundary
	shareRoot := []string{`\\server\share`}
	if err := pathguard.CheckAllowedRoots(`\\server\share\..\extra`, shareRoot); !errors.Is(err, pathguard.ErrViolation) {
		t.Fatalf("cross-share UNC traversal must fail, got %v", err)
	}
}

func TestEnsureWithinLocalDirAndRemoteBaseName(t *testing.T) {
	base := filepath.Join(t.TempDir(), "uncreated_downloads")
	outside := t.TempDir()
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "sym")); err == nil {
		if _, err := pathguard.EnsureWithinLocalDir(base, filepath.Join("sym", "deep", "escape.txt")); !errors.Is(err, pathguard.ErrViolation) {
			t.Fatalf("expected symlink escape violation, got %v", err)
		}
	}

	for _, bad := range []string{
		"",
		"   ",
		".",
		"..",
		"../outside.txt",
		"C:relative.txt",
		`D:..\escape.txt`,
		`/etc/passwd`,
		`\windows\win.ini`,
		"bad\x00name.txt",
		"bad\nname.txt",
	} {
		if _, err := pathguard.EnsureWithinLocalDir(base, bad); !errors.Is(err, pathguard.ErrViolation) {
			t.Errorf("EnsureWithinLocalDir(%q) = %v, want ErrViolation", bad, err)
		}
	}

	// Works even when baseDir does not exist on disk yet (resolving parent symlinks like /var -> /private/var).
	uncreatedBase := filepath.Join(t.TempDir(), "pending_dir")
	resolved, err := pathguard.EnsureWithinLocalDir(uncreatedBase, "sub/report.bin")
	if err != nil {
		t.Fatalf("EnsureWithinLocalDir on uncreated baseDir failed: %v", err)
	}
	if !strings.HasSuffix(resolved, filepath.Join("pending_dir", "sub", "report.bin")) {
		t.Fatalf("unexpected resolved path: %q", resolved)
	}

	cases := []struct {
		in   string
		want string
	}{
		{"", "download.bin"},
		{"/", "download.bin"},
		{`C:\`, "download.bin"},
		{`C:`, "download.bin"},
		{`\\?\C:\`, "download.bin"},
		{`\\server\share`, "download.bin"},
		{`\\server\share\`, "download.bin"},
		{`\\server\share\payload.exe`, "payload.exe"},
		{`C:\inetpub\wwwroot\web.config`, "web.config"},
		{"/sandbox/file.txt:$DATA", "file.txt_$DATA"},
		{"C:\\sandbox\\CON.txt", "_CON.txt"},
		{"/sandbox/bad\x00\nname.bin", "bad__name.bin"},
		{"/sandbox/trailing. ", "trailing"},
	}
	for _, tc := range cases {
		got := pathguard.RemoteBaseName(tc.in)
		if got != tc.want {
			t.Errorf("RemoteBaseName(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if _, err := pathguard.EnsureWithinLocalDir(base, got); err != nil {
			t.Errorf("RemoteBaseName(%q) = %q rejected by EnsureWithinLocalDir: %v", tc.in, got, err)
		}
	}
}
