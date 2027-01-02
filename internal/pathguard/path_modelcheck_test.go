package pathguard_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unicode"

	"noone/internal/pathguard"
)

// Independent reference stack-machine specification (shares zero internal helpers with pathguard).
func modelHasControl(s string) bool {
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

func modelIsWinReserved(seg string) bool {
	stem := seg
	if idx := strings.IndexByte(stem, '.'); idx >= 0 {
		stem = stem[:idx]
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

func modelValidWinSeg(seg string) bool {
	if seg == "" || seg == "." || seg == ".." {
		return false
	}
	if strings.ContainsAny(seg, `<>:"|?*`) {
		return false
	}
	if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
		return false
	}
	return !modelIsWinReserved(seg)
}

func modelIsDeviceOrExtPrefix(s string) (isDevice, isExt bool) {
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

// specAllowsPOSIX evaluates containment against root "/sandbox" via an independent stack machine.
func specAllowsPOSIX(cand string) bool {
	if strings.TrimSpace(cand) == "" || modelHasControl(cand) {
		return false
	}
	if isDev, isExt := modelIsDeviceOrExtPrefix(cand); isDev || isExt {
		return false
	}
	if cand[0] != '/' {
		return false
	}
	runStack := func(body string) []string {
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
	primary := runStack(cand[1:])
	if len(primary) == 0 || primary[0] != "sandbox" {
		return false
	}
	if strings.IndexByte(cand, '\\') >= 0 {
		mixed := runStack(strings.ReplaceAll(cand[1:], `\`, "/"))
		if len(mixed) == 0 || mixed[0] != "sandbox" {
			return false
		}
	}
	return true
}

// specAllowsWinDrive evaluates containment against root `C:\sandbox` via an independent stack machine.
func specAllowsWinDrive(cand string) bool {
	if strings.TrimSpace(cand) == "" || modelHasControl(cand) {
		return false
	}
	isDev, isExt := modelIsDeviceOrExtPrefix(cand)
	if isDev {
		return false
	}
	p := cand
	forbidDots := false
	if isExt {
		if len(cand) < 7 || (cand[3] != '/' && cand[3] != '\\') {
			return false
		}
		p = cand[4:]
		forbidDots = true
	}
	isAlpha := func(b byte) bool { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }
	if len(p) < 3 || !isAlpha(p[0]) || p[1] != ':' || (p[2] != '\\' && p[2] != '/') {
		return false
	}
	if p[0] != 'c' && p[0] != 'C' {
		return false
	}
	var st []string
	for seg := range strings.SplitSeq(strings.ReplaceAll(p[3:], `\`, "/"), "/") {
		if seg == "" {
			continue
		}
		if seg == "." {
			if forbidDots {
				return false
			}
			continue
		}
		if seg == ".." {
			if forbidDots {
				return false
			}
			if len(st) > 0 {
				st = st[:len(st)-1]
			}
			continue
		}
		if !modelValidWinSeg(seg) {
			return false
		}
		st = append(st, strings.ToLower(seg))
	}
	return len(st) >= 1 && st[0] == "sandbox"
}

// specAllowsWinUNC evaluates containment against root `\\server\share\sandbox` via an independent stack machine.
func specAllowsWinUNC(cand string) bool {
	if strings.TrimSpace(cand) == "" || modelHasControl(cand) {
		return false
	}
	isDev, isExt := modelIsDeviceOrExtPrefix(cand)
	if isDev {
		return false
	}
	p := cand
	forbidDots := false
	if isExt {
		if len(cand) < 8 || (cand[3] != '/' && cand[3] != '\\') || !strings.EqualFold(cand[4:7], "UNC") || (cand[7] != '/' && cand[7] != '\\') {
			return false
		}
		p = `\\` + cand[8:]
		forbidDots = true
	}
	hasUNCSlashes := len(p) >= 2 && ((p[0] == '\\' && p[1] == '\\') || (p[0] == '/' && p[1] == '/'))
	if len(p) < 5 || !hasUNCSlashes {
		return false
	}
	if p[2] == '/' || p[2] == '\\' {
		return false
	}
	parts := strings.SplitN(strings.ReplaceAll(p[2:], `\`, "/"), "/", 3)
	if len(parts) < 2 || !modelValidWinSeg(parts[0]) || !modelValidWinSeg(parts[1]) {
		return false
	}
	if !strings.EqualFold(parts[0], "server") || !strings.EqualFold(parts[1], "share") {
		return false
	}
	var st []string
	if len(parts) == 3 {
		for seg := range strings.SplitSeq(parts[2], "/") {
			if seg == "" {
				continue
			}
			if seg == "." {
				if forbidDots {
					return false
				}
				continue
			}
			if seg == ".." {
				if forbidDots || len(st) == 0 {
					return false
				}
				st = st[:len(st)-1]
				continue
			}
			if !modelValidWinSeg(seg) {
				return false
			}
			st = append(st, strings.ToLower(seg))
		}
	}
	return len(st) >= 1 && st[0] == "sandbox"
}

func resolveWithoutCleanPrepass(base, posixAbs string) string {
	// Walk POSIX path components against real filesystem using EvalSymlinks on existing prefixes
	// without filepath.Join's premature lexical .. collapse before symlink evaluation.
	cur := base
	for seg := range strings.SplitSeq(posixAbs[1:], "/") {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if realCur, err := filepath.EvalSymlinks(cur); err == nil {
				cur = realCur
			}
			if cur != base {
				cur = filepath.Dir(cur)
			}
			continue
		}
		next := filepath.Join(cur, seg)
		if realNext, err := filepath.EvalSymlinks(next); err == nil {
			cur = realNext
		} else {
			cur = next
		}
	}
	return cur
}

func TestBoundedExhaustiveTokenModelChecker(t *testing.T) {
	tokens := []string{
		"/",
		`\`,
		`\\server\share\`,
		"C:",
		`C:\`,
		`\\?\C:\`,
		".",
		"..",
		"sandbox",
		"sandbox2",
		"a.",
		"a ",
		"CON",
		"a:$DATA",
		"\x00",
	}

	tempRoot := t.TempDir()
	realTempRoot, err := filepath.EvalSymlinks(tempRoot)
	if err != nil {
		t.Fatalf("EvalSymlinks(tempRoot): %v", err)
	}
	realSandbox := filepath.Join(realTempRoot, "sandbox")
	realSandbox2 := filepath.Join(realTempRoot, "sandbox2")
	for _, dir := range []string{
		realSandbox,
		filepath.Join(realSandbox, "sandbox"),
		filepath.Join(realSandbox, "sandbox2"),
		realSandbox2,
		filepath.Join(realSandbox2, "sandbox"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", dir, err)
		}
	}
	_ = os.WriteFile(filepath.Join(realSandbox, "ok.txt"), []byte("ok"), 0o644)
	hasSymlink := os.Symlink(realSandbox2, filepath.Join(realSandbox, "escape_link")) == nil

	sandboxOSRoot, err := os.OpenRoot(realSandbox)
	if err != nil {
		t.Fatalf("os.OpenRoot: %v", err)
	}
	defer sandboxOSRoot.Close()

	posixRoots := []string{"/sandbox"}
	winRoots := []string{`C:\sandbox`}
	uncRoots := []string{`\\server\share\sandbox`}

	var (
		totalChecked  int
		posixAccepted int
		winAccepted   int
		uncAccepted   int
		localAccepted int
	)

	verifyCandidate := func(cand string) {
		totalChecked++

		gotPOSIX := pathguard.CheckAllowedRoots(cand, posixRoots) == nil
		wantPOSIX := specAllowsPOSIX(cand)
		if gotPOSIX != wantPOSIX {
			t.Fatalf("POSIX model mismatch for %q: pathguard=%v spec=%v", cand, gotPOSIX, wantPOSIX)
		}
		if gotWithin := pathguard.WithinAnyRootForOS(cand, posixRoots, false); gotWithin != wantPOSIX {
			t.Fatalf("WithinAnyRootForOS(POSIX) mismatch for %q: got=%v spec=%v", cand, gotWithin, wantPOSIX)
		}

		gotWin := pathguard.CheckAllowedRoots(cand, winRoots) == nil
		wantWin := specAllowsWinDrive(cand)
		if gotWin != wantWin {
			t.Fatalf("WinDrive model mismatch for %q: pathguard=%v spec=%v", cand, gotWin, wantWin)
		}
		if gotWithin := pathguard.WithinAnyRootForOS(cand, winRoots, true); gotWithin != wantWin {
			t.Fatalf("WithinAnyRootForOS(WinDrive) mismatch for %q: got=%v spec=%v", cand, gotWithin, wantWin)
		}

		gotUNC := pathguard.CheckAllowedRoots(cand, uncRoots) == nil
		wantUNC := specAllowsWinUNC(cand)
		if gotUNC != wantUNC {
			t.Fatalf("WinUNC model mismatch for %q: pathguard=%v spec=%v", cand, gotUNC, wantUNC)
		}
		if gotWithin := pathguard.WithinAnyRootForOS(cand, uncRoots, true); gotWithin != wantUNC {
			t.Fatalf("WithinAnyRootForOS(WinUNC) mismatch for %q: got=%v spec=%v", cand, gotWithin, wantUNC)
		}

		if gotPOSIX {
			posixAccepted++
			if runtime.GOOS != "windows" {
				resolved := resolveWithoutCleanPrepass(realTempRoot, cand)
				if resolved != realSandbox && !strings.HasPrefix(resolved, realSandbox+string(os.PathSeparator)) {
					t.Fatalf("POSIX false positive escaped real temp tree for %q: resolved=%q sandbox=%q", cand, resolved, realSandbox)
				}
				relToSandbox := strings.TrimPrefix(resolved, realSandbox)
				relToSandbox = strings.TrimPrefix(relToSandbox, string(os.PathSeparator))
				if relToSandbox != "" {
					// os.Root rejects any path that traverses outside realSandbox; ENOENT/ENOTDIR are non-escape FS states.
					if _, statErr := sandboxOSRoot.Stat(relToSandbox); statErr != nil && !os.IsNotExist(statErr) && !errors.Is(statErr, syscall.ENOTDIR) {
						t.Fatalf("os.Root rejected accepted relative path %q (from %q): %v", relToSandbox, cand, statErr)
					}
				}
			}
		}
		if gotWin {
			winAccepted++
		}
		if gotUNC {
			uncAccepted++
		}
	}

	// 1. Exhaustive depth 1..4 raw token concatenation (15 + 225 + 3,375 + 50,625 = 54,240 paths).
	for _, t1 := range tokens {
		verifyCandidate(t1)
		for _, t2 := range tokens {
			p2 := t1 + t2
			verifyCandidate(p2)
			for _, t3 := range tokens {
				p3 := p2 + t3
				verifyCandidate(p3)
				for _, t4 := range tokens {
					verifyCandidate(p3 + t4)
				}
			}
		}
	}

	// 2. Exhaustive multi-segment depth 1..3 over critical segment tokens under all root/device prefixes.
	prefixes := []string{"", "/", `C:`, `C:\`, `\\?\C:\`, `\\.\C:\`, `\\server\share\`, `\\?\UNC\server\share\`}
	segTokens := []string{"sandbox", "sandbox2", ".", "..", "a.", "a ", "CON", "a:$DATA", "\x00"}
	seps := []string{"/", `\`}
	for _, pref := range prefixes {
		for _, sep := range seps {
			for _, s1 := range segTokens {
				verifyCandidate(pref + s1)
				for _, s2 := range segTokens {
					p2 := pref + s1 + sep + s2
					verifyCandidate(p2)
					for _, s3 := range segTokens {
						verifyCandidate(p2 + sep + s3)
					}
				}
			}
		}
	}

	// 3. Local temp tree + os.Root + symlink escape check for EnsureWithinLocalDir.
	localSegs := []string{"sandbox", "sandbox2", ".", "..", "ok.txt", "escape_link", "a.", "\x00"}
	for _, s1 := range localSegs {
		for _, s2 := range localSegs {
			for _, cand := range []string{s1, s1 + "/" + s2, s1 + `\` + s2} {
				resolved, lerr := pathguard.EnsureWithinLocalDir(realSandbox, cand)
				if lerr != nil {
					continue
				}
				localAccepted++
				rel, relErr := filepath.Rel(realSandbox, resolved)
				if relErr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
					t.Fatalf("EnsureWithinLocalDir(%q) escaped realSandbox: resolved=%q rel=%q", cand, resolved, rel)
				}
				if _, statErr := sandboxOSRoot.Stat(rel); statErr != nil && !os.IsNotExist(statErr) && !errors.Is(statErr, syscall.ENOTDIR) {
					t.Fatalf("os.Root rejected EnsureWithinLocalDir accepted path %q (rel=%q): %v", cand, rel, statErr)
				}
			}
		}
	}
	if hasSymlink {
		if _, err := pathguard.EnsureWithinLocalDir(realSandbox, "escape_link/ok.txt"); err == nil {
			t.Fatal("EnsureWithinLocalDir must reject escape_link symlink pointing outside sandbox")
		}
	}

	if totalChecked < 54240 || posixAccepted == 0 || winAccepted == 0 || uncAccepted == 0 || localAccepted == 0 {
		t.Fatalf("unexpected model check coverage counts: total=%d posix=%d win=%d unc=%d local=%d",
			totalChecked, posixAccepted, winAccepted, uncAccepted, localAccepted)
	}
}
