package pathguard_test

import (
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/pathguard"
)

func TestPathGuardDeterministicRandomProperties(t *testing.T) {
	rng := rand.New(rand.NewPCG(0x4e4f4f4e455f5047, 0x20260418))

	prefixes := []string{
		"",
		"/",
		"//",
		`C:`,
		`C:\`,
		`c:/`,
		`D:\`,
		`\\?\C:\`,
		`//?/c:/`,
		`\\.\C:\`,
		`\\?\GLOBALROOT\`,
		`\\server\share\`,
		`//SERVER/SHARE/`,
		`\\?\UNC\server\share\`,
		`\\extrasrv\share\`,
	}
	segments := []string{
		"sandbox",
		"SANDBOX",
		"sandbox2",
		"sub",
		"app",
		"file.txt",
		"report.tar.gz",
		".",
		"..",
		"",
		"trailing.",
		"trailing ",
		"CON",
		"con.log",
		"COM1.bin",
		"LPT2",
		"ads.txt:$DATA",
		"nul\x00byte",
		"ctrl\x07bell",
		"ctrl\nnewline",
		"报告-2026.json",
	}
	seps := []string{"/", `\`}

	posixRoots := []string{"/sandbox"}
	winRoots := []string{`C:\sandbox`}
	uncRoots := []string{`\\server\share\sandbox`}
	baseDir := t.TempDir()

	const totalSamples = 1500
	for i := range totalSamples {
		pref := prefixes[rng.IntN(len(prefixes))]
		depth := 1 + rng.IntN(6)
		var b strings.Builder
		b.WriteString(pref)
		for d := range depth {
			if d > 0 {
				b.WriteString(seps[rng.IntN(len(seps))])
			}
			b.WriteString(segments[rng.IntN(len(segments))])
		}
		if rng.IntN(6) == 0 {
			b.WriteString(seps[rng.IntN(len(seps))])
		}
		cand := b.String()

		// Property 1: Exact agreement with independent stack-machine specifications across all 3 root classes.
		gotPOSIX := pathguard.CheckAllowedRoots(cand, posixRoots) == nil
		if want := specAllowsPOSIX(cand); gotPOSIX != want {
			t.Fatalf("[iter %d] POSIX mismatch on %q: got=%v want=%v", i, cand, gotPOSIX, want)
		}
		if gotOS := pathguard.WithinAnyRootForOS(cand, posixRoots, false); gotOS != gotPOSIX {
			t.Fatalf("[iter %d] POSIX WithinAnyRootForOS mismatch on %q: got=%v want=%v", i, cand, gotOS, gotPOSIX)
		}

		gotWin := pathguard.CheckAllowedRoots(cand, winRoots) == nil
		if want := specAllowsWinDrive(cand); gotWin != want {
			t.Fatalf("[iter %d] WinDrive mismatch on %q: got=%v want=%v", i, cand, gotWin, want)
		}
		if gotOS := pathguard.WithinAnyRootForOS(cand, winRoots, true); gotOS != gotWin {
			t.Fatalf("[iter %d] WinDrive WithinAnyRootForOS mismatch on %q: got=%v want=%v", i, cand, gotOS, gotWin)
		}

		gotUNC := pathguard.CheckAllowedRoots(cand, uncRoots) == nil
		if want := specAllowsWinUNC(cand); gotUNC != want {
			t.Fatalf("[iter %d] WinUNC mismatch on %q: got=%v want=%v", i, cand, gotUNC, want)
		}
		if gotOS := pathguard.WithinAnyRootForOS(cand, uncRoots, true); gotOS != gotUNC {
			t.Fatalf("[iter %d] WinUNC WithinAnyRootForOS mismatch on %q: got=%v want=%v", i, cand, gotOS, gotUNC)
		}

		// Property 2: RemoteBaseName normalization always yields a safe single filename accepted by EnsureWithinLocalDir.
		base := pathguard.RemoteBaseName(cand)
		if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `/\:`) || pathguard.HasControlChar(base) {
			t.Fatalf("[iter %d] unsafe RemoteBaseName(%q) = %q", i, cand, base)
		}
		if pathguard.IsWindowsReservedName(base) || strings.HasSuffix(base, ".") || strings.HasSuffix(base, " ") {
			t.Fatalf("[iter %d] Windows-unsafe RemoteBaseName(%q) = %q", i, cand, base)
		}
		if resolved, err := pathguard.EnsureWithinLocalDir(baseDir, base); err != nil {
			t.Fatalf("[iter %d] EnsureWithinLocalDir rejected RemoteBaseName(%q)=%q: %v", i, cand, base, err)
		} else if filepath.Base(resolved) != base {
			t.Fatalf("[iter %d] resolved base %q != %q", i, filepath.Base(resolved), base)
		}
	}
}
