package buildinfo

import (
	"cmp"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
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

type Semver struct {
	Major int
	Minor int
	Patch int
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

func ParseSemver(v string) (Semver, bool) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(v), "v")
	if trimmed == "" {
		return Semver{}, false
	}
	coreAndPre, buildMeta, _ := strings.Cut(trimmed, "+")
	core, pre, hasPre := strings.Cut(coreAndPre, "-")
	if hasPre && pre == "" {
		return Semver{}, false
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Semver{}, false
	}
	var nums [3]int
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return Semver{}, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return Semver{}, false
		}
		nums[i] = n
	}
	if hasPre {
		for _, id := range strings.Split(pre, ".") {
			if id == "" {
				return Semver{}, false
			}
			for _, r := range id {
				if (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '-' {
					return Semver{}, false
				}
			}
		}
	}
	return Semver{
		Major: nums[0],
		Minor: nums[1],
		Patch: nums[2],
		Pre:   pre,
		Build: buildMeta,
	}, true
}

func CompareSemver(a, b string) int {
	sa, okA := ParseSemver(a)
	sb, okB := ParseSemver(b)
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
	s, ok := ParseSemver(v)
	if !ok {
		return false
	}
	if strings.Contains(strings.ToLower(s.Pre), "dirty") || strings.Contains(strings.ToLower(s.Build), "dirty") {
		return false
	}
	if reGitDescribePre.MatchString(s.Pre) {
		return false
	}
	return true
}

func IsPrerelease(v string) bool {
	s, ok := ParseSemver(v)
	if !ok || s.Pre == "" {
		return false
	}
	return IsReleased(v)
}
