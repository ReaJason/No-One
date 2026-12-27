package buildinfo

import "testing"

func TestCompareVersionsOrder(t *testing.T) {
	ordered := []string{
		"0.1.0-alpha.1",
		"0.1.0-alpha.2",
		"0.1.0-alpha.10",
		"0.1.0-beta.1",
		"0.1.0-rc.1",
		"0.1.0",
		"0.1.1-alpha.1",
		"0.1.1",
		"2026.12.0-alpha.1",
		"2026.12.0-alpha.2",
		"2026.12.0-alpha.10",
		"2026.12.0-beta.1",
		"2026.12.0-rc.1",
		"2026.12.0",
		"2026.12.1",
		"2027.1.0-alpha.1",
		"2027.1.0",
		"2027.10.0",
	}
	for i := range ordered {
		if got := CompareVersions(ordered[i], ordered[i]); got != 0 {
			t.Fatalf("CompareVersions(%q, %q) = %d, want 0", ordered[i], ordered[i], got)
		}
		if got := CompareVersions("v"+ordered[i], ordered[i]+"+build.1"); got != 0 {
			t.Fatalf("CompareVersions with v prefix/build metadata = %d, want 0", got)
		}
		for j := i + 1; j < len(ordered); j++ {
			if got := CompareVersions(ordered[i], ordered[j]); got >= 0 {
				t.Fatalf("CompareVersions(%q, %q) = %d, want < 0", ordered[i], ordered[j], got)
			}
			if got := CompareVersions(ordered[j], ordered[i]); got <= 0 {
				t.Fatalf("CompareVersions(%q, %q) = %d, want > 0", ordered[j], ordered[i], got)
			}
		}
	}
}

func TestIsReleasedCalVerAndPrerelease(t *testing.T) {
	cases := []struct {
		version    string
		released   bool
		calver     bool
		prerelease bool
	}{
		{"dev", false, false, false},
		{"", false, false, false},
		{"0.1.0-3-g0bcb2cc", false, false, false},
		{"v0.1.0-dirty", false, false, false},
		{"0.1.0+dirty", false, false, false},
		{"2026.12.0-3-g0bcb2cc", false, false, false},
		{"v2026.12.0-dirty", false, false, false},
		{"2026.12.0+dirty", false, false, false},
		{"2026.13.0", false, false, false},
		{"2026.0.0", false, false, false},
		{"2025.12.0", false, false, false},
		{"2027.01.0", false, false, false},
		{"2026.12.0+", false, false, false},
		{"v0.1.0-alpha.1", true, false, true},
		{"0.1.1-alpha.1", true, false, true},
		{"v0.1.0", true, false, false},
		{"v2026.12.0-alpha.1", true, true, true},
		{"2026.12.0-beta.2+sha.abc", true, true, true},
		{"v2026.12.0", true, true, false},
		{"2027.1.0", true, true, false},
		{"2027.1.0+sha-1234", true, true, false},
	}
	for _, tc := range cases {
		if got := IsReleased(tc.version); got != tc.released {
			t.Errorf("IsReleased(%q) = %v, want %v", tc.version, got, tc.released)
		}
		if got := IsCalVerReleased(tc.version); got != tc.calver {
			t.Errorf("IsCalVerReleased(%q) = %v, want %v", tc.version, got, tc.calver)
		}
		if got := IsPrerelease(tc.version); got != tc.prerelease {
			t.Errorf("IsPrerelease(%q) = %v, want %v", tc.version, got, tc.prerelease)
		}
	}
}

func TestValidateCalVerRelease(t *testing.T) {
	valid := []string{
		"2026.12.0",
		"2026.12.1",
		"2027.1.0",
		"2027.9.15",
		"2026.12.0-alpha.1",
		"2026.12.0-beta.2",
		"2026.12.0-rc.10",
		"2026.12.0+sha.4e5d14a",
		"2026.12.0-rc.1+sha-4e5d14a",
		"2099.12.65535",
	}
	for _, v := range valid {
		if err := ValidateCalVerRelease(v); err != nil {
			t.Errorf("ValidateCalVerRelease(%q) unexpected error: %v", v, err)
		}
		if _, ok := ParseCalVer(v); !ok {
			t.Errorf("ParseCalVer(%q) = false, want true", v)
		}
	}

	invalid := []string{
		"",
		"dev",
		"v2026.12.0",
		"V2026.12.0",
		"0.1.0",
		"1.0.0",
		"26.12.0",
		"2025.12.0",
		"10000.1.0",
		"2026.0.0",
		"2026.13.0",
		"2027.01.0",
		"2026.12.01",
		"2026.12",
		"2026.12.0.1",
		"2026.12.65536",
		"2026.12.0-",
		"2026.12.0+",
		"2026.12.0-rc.01",
		"2026.12.0-dirty",
		"2026.12.0+DIRTY",
		"2026.12.0-3-g0bcb2cc",
		"2026.12.0+a+b",
	}
	for _, v := range invalid {
		if err := ValidateCalVerRelease(v); err == nil {
			t.Errorf("ValidateCalVerRelease(%q) = nil, want error", v)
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

	SetFallbackVersion("v2026.12.0-beta.1")
	if got := EffectiveVersion(); got != "2026.12.0-beta.1" {
		t.Fatalf("EffectiveVersion() with fallback = %q, want 2026.12.0-beta.1", got)
	}

	Version = "v2026.12.0-rc.1"
	if got := EffectiveVersion(); got != "2026.12.0-rc.1" {
		t.Fatalf("EffectiveVersion() with ldflag = %q, want 2026.12.0-rc.1", got)
	}
}
