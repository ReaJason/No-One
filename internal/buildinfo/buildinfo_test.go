package buildinfo

import "testing"

func TestCompareSemverOrder(t *testing.T) {
	ordered := []string{
		"0.1.0-alpha.1",
		"0.1.0-alpha.2",
		"0.1.0-alpha.10",
		"0.1.0-beta.1",
		"0.1.0-beta.2",
		"0.1.0-rc.1",
		"0.1.0",
		"0.1.1-alpha.1",
		"0.1.1",
		"1.0.0",
	}
	for i := 0; i < len(ordered); i++ {
		if got := CompareSemver(ordered[i], ordered[i]); got != 0 {
			t.Fatalf("CompareSemver(%q, %q) = %d, want 0", ordered[i], ordered[i], got)
		}
		if got := CompareSemver("v"+ordered[i], ordered[i]+"+build.1"); got != 0 {
			t.Fatalf("CompareSemver with v prefix/build metadata = %d, want 0", got)
		}
		for j := i + 1; j < len(ordered); j++ {
			if got := CompareSemver(ordered[i], ordered[j]); got >= 0 {
				t.Fatalf("CompareSemver(%q, %q) = %d, want < 0", ordered[i], ordered[j], got)
			}
			if got := CompareSemver(ordered[j], ordered[i]); got <= 0 {
				t.Fatalf("CompareSemver(%q, %q) = %d, want > 0", ordered[j], ordered[i], got)
			}
		}
	}
}

func TestIsReleasedAndIsPrerelease(t *testing.T) {
	cases := []struct {
		version    string
		released   bool
		prerelease bool
	}{
		{"dev", false, false},
		{"", false, false},
		{"0.1.0-3-g0bcb2cc", false, false},
		{"v0.1.0-dirty", false, false},
		{"0.1.0+dirty", false, false},
		{"v0.1.0-alpha.1", true, true},
		{"0.1.0-beta.2+sha.abc", true, true},
		{"v0.1.0", true, false},
		{"1.2.3", true, false},
	}
	for _, tc := range cases {
		if got := IsReleased(tc.version); got != tc.released {
			t.Errorf("IsReleased(%q) = %v, want %v", tc.version, got, tc.released)
		}
		if got := IsPrerelease(tc.version); got != tc.prerelease {
			t.Errorf("IsPrerelease(%q) = %v, want %v", tc.version, got, tc.prerelease)
		}
	}
}

func TestEffectiveVersionPrecedence(t *testing.T) {
	origVer := Version
	t.Cleanup(func() {
		Version = origVer
		SetFallbackVersion("")
	})

	Version = ""
	SetFallbackVersion("")
	if got := EffectiveVersion(); got != "dev" {
		t.Fatalf("EffectiveVersion() = %q, want dev", got)
	}

	SetFallbackVersion("v0.1.0-beta.1")
	if got := EffectiveVersion(); got != "0.1.0-beta.1" {
		t.Fatalf("EffectiveVersion() with fallback = %q, want 0.1.0-beta.1", got)
	}

	Version = "v0.1.0-rc.1"
	if got := EffectiveVersion(); got != "0.1.0-rc.1" {
		t.Fatalf("EffectiveVersion() with ldflag = %q, want 0.1.0-rc.1", got)
	}
}
