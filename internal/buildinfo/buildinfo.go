package buildinfo

import (
	"cmp"
	"fmt"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
)

const (
	MinCalVerYear     = 2026
	MaxVersionSegment = 65535
)

var (
	Version   string
	Commit    string
	BuildDate string
)

var (
	fallbackMu      sync.RWMutex
	fallbackVersion string
)

var reGitDescribePre = regexp.MustCompile(`^\d+-g[0-9a-f]+`)

type ReleaseVersion struct {
	Major int
	Minor int
	Patch int
	Pre   string
	Build string
}

type CalVer struct {
	Year  int
	Month int
	Micro int
	Pre   string
	Build string
}

func RawVersion() string {
	return strings.TrimSpace(Version)
}

func SetFallbackVersion(v string) {
	fallbackMu.Lock()
	fallbackVersion = strings.TrimSpace(v)
	fallbackMu.Unlock()
}

func NormalizeVersion(v string) string {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" || strings.EqualFold(trimmed, "dev") {
		return "dev"
	}
	return strings.TrimPrefix(trimmed, "v")
}

func EffectiveVersion() string {
	if raw := strings.TrimSpace(Version); raw != "" {
		return NormalizeVersion(raw)
	}
	fallbackMu.RLock()
	fb := fallbackVersion
	fallbackMu.RUnlock()
	if fb != "" {
		return NormalizeVersion(fb)
	}
	return "dev"
}

func EffectiveCommit() string {
	if raw := strings.TrimSpace(Commit); raw != "" {
		return raw
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	var rev string
	var modified bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = strings.TrimSpace(s.Value)
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if rev == "" {
		return ""
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if modified {
		return rev + "-dirty"
	}
	return rev
}

func validIdentifiers(s string, rejectNumericLeadingZero bool) bool {
	if s == "" {
		return false
	}
	for id := range strings.SplitSeq(s, ".") {
		if id == "" {
			return false
		}
		allDigits := true
		for _, r := range id {
			if (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '-' {
				return false
			}
			if r < '0' || r > '9' {
				allDigits = false
			}
		}
		if rejectNumericLeadingZero && allDigits && len(id) > 1 && id[0] == '0' {
			return false
		}
	}
	return true
}

func isNonReleaseSuffix(pre, build string) bool {
	if strings.Contains(strings.ToLower(pre), "dirty") || strings.Contains(strings.ToLower(build), "dirty") {
		return true
	}
	return reGitDescribePre.MatchString(pre)
}

// ParseReleaseVersion parses CalVer (YYYY.MM.MICRO) and legacy SemVer (0.x.y) release versions.
// Four-digit major components are validated against calendar bounds so malformed CalVer tags fail early.
func ParseReleaseVersion(v string) (ReleaseVersion, bool) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(v), "v")
	if trimmed == "" {
		return ReleaseVersion{}, false
	}
	coreAndPre, buildMeta, hasBuild := strings.Cut(trimmed, "+")
	if hasBuild && !validIdentifiers(buildMeta, false) {
		return ReleaseVersion{}, false
	}
	core, pre, hasPre := strings.Cut(coreAndPre, "-")
	if hasPre && !validIdentifiers(pre, false) {
		return ReleaseVersion{}, false
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return ReleaseVersion{}, false
	}
	var nums [3]int
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return ReleaseVersion{}, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return ReleaseVersion{}, false
		}
		nums[i] = n
	}
	if nums[0] >= 1000 {
		if nums[0] < MinCalVerYear || nums[0] > 9999 || nums[1] < 1 || nums[1] > 12 || nums[2] > MaxVersionSegment {
			return ReleaseVersion{}, false
		}
	}
	return ReleaseVersion{
		Major: nums[0],
		Minor: nums[1],
		Patch: nums[2],
		Pre:   pre,
		Build: buildMeta,
	}, true
}

func ParseCalVer(v string) (CalVer, bool) {
	rv, ok := ParseReleaseVersion(v)
	if !ok {
		return CalVer{}, false
	}
	if rv.Major < MinCalVerYear || rv.Major > 9999 || rv.Minor < 1 || rv.Minor > 12 || rv.Patch < 0 || rv.Patch > MaxVersionSegment {
		return CalVer{}, false
	}
	if rv.Pre != "" && !validIdentifiers(rv.Pre, true) {
		return CalVer{}, false
	}
	return CalVer{
		Year:  rv.Major,
		Month: rv.Minor,
		Micro: rv.Patch,
		Pre:   rv.Pre,
		Build: rv.Build,
	}, true
}

func ValidateCalVerRelease(v string) error {
	trimmed := strings.TrimSpace(v)
	if trimmed == "" || trimmed != v {
		return fmt.Errorf("invalid CalVer release version %q: expected YYYY.MM.MICRO (e.g. 2026.12.0 or 2026.12.0-rc.1)", v)
	}
	if strings.HasPrefix(trimmed, "v") || strings.HasPrefix(trimmed, "V") {
		return fmt.Errorf("invalid CalVer release version %q: must not include leading 'v' (expected YYYY.MM.MICRO, e.g. 2026.12.0)", v)
	}
	cv, ok := ParseCalVer(trimmed)
	if !ok {
		return fmt.Errorf(
			"invalid CalVer release version %q: expected YYYY.MM.MICRO[-PRERELEASE][+BUILD] with year in %d..9999, unpadded month in 1..12, and micro in 0..%d",
			v,
			MinCalVerYear,
			MaxVersionSegment,
		)
	}
	if isNonReleaseSuffix(cv.Pre, cv.Build) {
		return fmt.Errorf("invalid CalVer release version %q: dirty or git-describe suffix is not allowed", v)
	}
	return nil
}

func CompareVersions(a, b string) int {
	sa, okA := ParseReleaseVersion(a)
	sb, okB := ParseReleaseVersion(b)
	switch {
	case !okA && !okB:
		return strings.Compare(a, b)
	case !okA:
		return -1
	case !okB:
		return 1
	}
	if c := cmp.Compare(sa.Major, sb.Major); c != 0 {
		return c
	}
	if c := cmp.Compare(sa.Minor, sb.Minor); c != 0 {
		return c
	}
	if c := cmp.Compare(sa.Patch, sb.Patch); c != 0 {
		return c
	}
	return comparePre(sa.Pre, sb.Pre)
}

func comparePre(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	ax := strings.Split(a, ".")
	bx := strings.Split(b, ".")
	for i := 0; i < len(ax) && i < len(bx); i++ {
		an, errA := strconv.ParseUint(ax[i], 10, 64)
		bn, errB := strconv.ParseUint(bx[i], 10, 64)
		switch {
		case errA == nil && errB == nil:
			if c := cmp.Compare(an, bn); c != 0 {
				return c
			}
		case errA == nil:
			return -1
		case errB == nil:
			return 1
		default:
			if c := strings.Compare(ax[i], bx[i]); c != 0 {
				return c
			}
		}
	}
	return cmp.Compare(len(ax), len(bx))
}

func IsReleased(v string) bool {
	s, ok := ParseReleaseVersion(v)
	if !ok {
		return false
	}
	return !isNonReleaseSuffix(s.Pre, s.Build)
}

func IsCalVerReleased(v string) bool {
	cv, ok := ParseCalVer(v)
	if !ok {
		return false
	}
	return !isNonReleaseSuffix(cv.Pre, cv.Build)
}

func IsPrerelease(v string) bool {
	s, ok := ParseReleaseVersion(v)
	if !ok || s.Pre == "" {
		return false
	}
	return !isNonReleaseSuffix(s.Pre, s.Build)
}
