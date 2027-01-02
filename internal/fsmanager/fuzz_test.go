package fsmanager_test

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"noone/internal/dotnetexec"
	"noone/internal/fsmanager"
	"noone/internal/httpdownload"
	"noone/internal/javaexec"
)

func fuzzOracleHasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	for _, r := range s {
		if r >= 0x80 && unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func fuzzOracleWinReserved(seg string) bool {
	stem := seg
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	stem = strings.ToUpper(strings.TrimRight(stem, " ."))
	switch stem {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	for _, p := range []string{"COM", "LPT"} {
		if after, ok := strings.CutPrefix(stem, p); ok {
			if len(after) == 1 && after[0] >= '1' && after[0] <= '9' {
				return true
			}
			if after == "\u00b9" || after == "\u00b2" || after == "\u00b3" {
				return true
			}
		}
	}
	return false
}

func fuzzOracleValidWinSeg(seg string) bool {
	if seg == "" || seg == "." || seg == ".." {
		return false
	}
	if strings.ContainsAny(seg, `<>:"|?*`) || strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
		return false
	}
	return !fuzzOracleWinReserved(seg)
}

func fuzzOracleDeviceOrExt(s string) (isDev, isExt bool) {
	slash := func(b byte) bool { return b == '/' || b == '\\' }
	if len(s) >= 3 && slash(s[0]) && slash(s[1]) && s[2] == '.' && (len(s) == 3 || slash(s[3])) {
		return true, false
	}
	if len(s) >= 3 && slash(s[0]) && s[1] == '?' && s[2] == '?' && (len(s) == 3 || slash(s[3])) {
		return true, false
	}
	if len(s) >= 3 && slash(s[0]) && slash(s[1]) && s[2] == '?' && (len(s) == 3 || slash(s[3])) {
		return false, true
	}
	return false, false
}

// Independent segment-stack model for POSIX roots {"/sandbox", "/var/www/app"}.
func fuzzOracleAllowsPOSIX(target string) bool {
	if strings.TrimSpace(target) == "" || fuzzOracleHasControl(target) {
		return false
	}
	if isDev, isExt := fuzzOracleDeviceOrExt(target); isDev || isExt || target[0] != '/' {
		return false
	}
	eval := func(body string) []string {
		var st []string
		for seg := range strings.SplitSeq(body, "/") {
			switch seg {
			case "", ".":
				continue
			case "..":
				if len(st) > 0 {
					st = st[:len(st)-1]
				}
			default:
				st = append(st, seg)
			}
		}
		return st
	}
	matchesRoot := func(st []string) (int, bool) {
		if len(st) >= 1 && st[0] == "sandbox" {
			return 0, true
		}
		if len(st) >= 3 && st[0] == "var" && st[1] == "www" && st[2] == "app" {
			return 1, true
		}
		return -1, false
	}
	primary := eval(target[1:])
	rIdx, ok := matchesRoot(primary)
	if !ok {
		return false
	}
	if strings.IndexByte(target, '\\') >= 0 {
		mixed := eval(strings.ReplaceAll(target[1:], `\`, "/"))
		if rIdx == 0 && (len(mixed) < 1 || mixed[0] != "sandbox") {
			return false
		}
		if rIdx == 1 && (len(mixed) < 3 || mixed[0] != "var" || mixed[1] != "www" || mixed[2] != "app") {
			return false
		}
	}
	return true
}

// Independent segment-stack model for Windows drive root `C:\sandbox`.
func fuzzOracleAllowsWinDrive(target string) bool {
	if strings.TrimSpace(target) == "" || fuzzOracleHasControl(target) {
		return false
	}
	isDev, isExt := fuzzOracleDeviceOrExt(target)
	if isDev {
		return false
	}
	p := target
	forbidDots := false
	if isExt {
		if len(target) < 7 || (target[3] != '/' && target[3] != '\\') {
			return false
		}
		p = target[4:]
		forbidDots = true
	}
	if len(p) < 3 || (p[0] != 'c' && p[0] != 'C') || p[1] != ':' || (p[2] != '/' && p[2] != '\\') {
		return false
	}
	var st []string
	for seg := range strings.SplitSeq(strings.ReplaceAll(p[3:], `\`, "/"), "/") {
		switch seg {
		case "":
			continue
		case ".":
			if forbidDots {
				return false
			}
		case "..":
			if forbidDots {
				return false
			}
			if len(st) > 0 {
				st = st[:len(st)-1]
			}
		default:
			if !fuzzOracleValidWinSeg(seg) {
				return false
			}
			st = append(st, strings.ToLower(seg))
		}
	}
	return len(st) >= 1 && st[0] == "sandbox"
}

// Independent segment-stack model for Windows UNC root `\\server\share\sandbox`.
func fuzzOracleAllowsUNC(target string) bool {
	if strings.TrimSpace(target) == "" || fuzzOracleHasControl(target) {
		return false
	}
	isDev, isExt := fuzzOracleDeviceOrExt(target)
	if isDev {
		return false
	}
	p := target
	forbidDots := false
	if isExt {
		if len(target) < 8 || (target[3] != '/' && target[3] != '\\') || !strings.EqualFold(target[4:7], "UNC") || (target[7] != '/' && target[7] != '\\') {
			return false
		}
		p = `\\` + target[8:]
		forbidDots = true
	}
	hasUNCSlashes := len(p) >= 2 && ((p[0] == '\\' && p[1] == '\\') || (p[0] == '/' && p[1] == '/'))
	if len(p) < 5 || !hasUNCSlashes || p[2] == '/' || p[2] == '\\' {
		return false
	}
	parts := strings.SplitN(strings.ReplaceAll(p[2:], `\`, "/"), "/", 3)
	if len(parts) < 2 || !fuzzOracleValidWinSeg(parts[0]) || !fuzzOracleValidWinSeg(parts[1]) {
		return false
	}
	if !strings.EqualFold(parts[0], "server") || !strings.EqualFold(parts[1], "share") {
		return false
	}
	var st []string
	if len(parts) == 3 {
		for seg := range strings.SplitSeq(parts[2], "/") {
			switch seg {
			case "":
				continue
			case ".":
				if forbidDots {
					return false
				}
			case "..":
				if forbidDots || len(st) == 0 {
					return false
				}
				st = st[:len(st)-1]
			default:
				if !fuzzOracleValidWinSeg(seg) {
					return false
				}
				st = append(st, strings.ToLower(seg))
			}
		}
	}
	return len(st) >= 1 && st[0] == "sandbox"
}

func FuzzCheckAllowedRoots(f *testing.F) {
	f.Add("/sandbox/file.txt")
	f.Add("/sandbox/../etc/passwd")
	f.Add("/sandbox2/secret.txt")
	f.Add(`/sandbox\escaped.txt`)
	f.Add(`C:\sandbox\..\Windows\win.ini`)
	f.Add(`c:/sandbox/sub/file.txt`)
	f.Add(`C:sandbox\file.txt`)
	f.Add(`C:../secret.txt`)
	f.Add(`\\?\C:\sandbox\sub\ok.dll`)
	f.Add(`\\.\C:\sandbox\device.txt`)
	f.Add(`C:\sandbox\file.txt:$DATA`)
	f.Add(`C:\sandbox\CON.txt`)
	f.Add(`C:\sandbox\trailing.`)
	f.Add(`C:\sandbox\trailing `)
	f.Add(`\\server\share\sandbox\file.bin`)
	f.Add(`\\server\share\sandbox\..\..\extra\file.bin`)
	f.Add("relative/file.txt")
	f.Add("")
	f.Add("/sandbox/\x00/../etc/passwd")

	posixRoots := []string{"/sandbox", "/var/www/app"}
	winRoots := []string{`C:\sandbox`}
	uncRoots := []string{`\\server\share\sandbox`}
	baseDir := f.TempDir()

	f.Fuzz(func(t *testing.T, target string) {
		// 1. POSIX independent stack-machine oracle + 4-caller differential parity
		wantPOSIX := fuzzOracleAllowsPOSIX(target)
		fsPOSIX := fsmanager.CheckAllowedRoots(target, posixRoots) == nil
		httpPOSIX := httpdownload.PathWithinAnyRoot(target, posixRoots, false)
		javaPOSIX := javaexec.CheckAllowedRoots(target, posixRoots) == nil
		dotnetPOSIX := dotnetexec.CheckAllowedRoots(target, posixRoots) == nil
		if fsPOSIX != wantPOSIX || httpPOSIX != wantPOSIX || javaPOSIX != wantPOSIX || dotnetPOSIX != wantPOSIX {
			t.Fatalf("POSIX differential mismatch on %q: oracle=%v fs=%v http=%v java=%v dotnet=%v",
				target, wantPOSIX, fsPOSIX, httpPOSIX, javaPOSIX, dotnetPOSIX)
		}

		// 2. Windows drive independent stack-machine oracle + 4-caller differential parity
		wantWin := fuzzOracleAllowsWinDrive(target)
		fsWin := fsmanager.CheckAllowedRoots(target, winRoots) == nil
		httpWin := httpdownload.PathWithinAnyRoot(target, winRoots, true)
		javaWin := javaexec.CheckAllowedRoots(target, winRoots) == nil
		dotnetWin := dotnetexec.CheckAllowedRoots(target, winRoots) == nil
		if fsWin != wantWin || httpWin != wantWin || javaWin != wantWin || dotnetWin != wantWin {
			t.Fatalf("WinDrive differential mismatch on %q: oracle=%v fs=%v http=%v java=%v dotnet=%v",
				target, wantWin, fsWin, httpWin, javaWin, dotnetWin)
		}

		// 3. Windows UNC independent stack-machine oracle + 4-caller differential parity
		wantUNC := fuzzOracleAllowsUNC(target)
		fsUNC := fsmanager.CheckAllowedRoots(target, uncRoots) == nil
		httpUNC := httpdownload.PathWithinAnyRoot(target, uncRoots, true)
		javaUNC := javaexec.CheckAllowedRoots(target, uncRoots) == nil
		dotnetUNC := dotnetexec.CheckAllowedRoots(target, uncRoots) == nil
		if fsUNC != wantUNC || httpUNC != wantUNC || javaUNC != wantUNC || dotnetUNC != wantUNC {
			t.Fatalf("WinUNC differential mismatch on %q: oracle=%v fs=%v http=%v java=%v dotnet=%v",
				target, wantUNC, fsUNC, httpUNC, javaUNC, dotnetUNC)
		}

		// 4. RemoteBaseName normalization + EnsureWithinLocalDir composition invariant
		base := fsmanager.RemoteBaseName(target)
		if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `/\:`) || fuzzOracleHasControl(base) {
			t.Fatalf("RemoteBaseName(%q) returned unsafe base %q", target, base)
		}
		if _, err := fsmanager.EnsureWithinLocalDir(baseDir, base); err != nil {
			t.Fatalf("EnsureWithinLocalDir rejected RemoteBaseName(%q)=%q: %v", target, base, err)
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
	f.Add(`C:relative.txt`)
	f.Add(".")
	f.Add("")
	f.Add("a/b/../../../outside")
	f.Add("bad\x00file.txt")

	baseDir := f.TempDir()
	realBase, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		realBase = baseDir
	}

	f.Fuzz(func(t *testing.T, dest string) {
		resolved, err := fsmanager.EnsureWithinLocalDir(baseDir, dest)
		if err != nil {
			return
		}
		if fuzzOracleHasControl(dest) {
			t.Fatalf("EnsureWithinLocalDir accepted control char in %q", dest)
		}
		rel, relErr := filepath.Rel(realBase, resolved)
		if relErr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			t.Fatalf("EnsureWithinLocalDir(%q, %q) escaped baseDir: resolved=%q rel=%q err=%v", baseDir, dest, resolved, rel, relErr)
		}
	})
}
