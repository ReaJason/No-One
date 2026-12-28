package diag

import (
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
)

func canonicalizeIP(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	addr, zone, hasZone := strings.Cut(s, "%")
	if ip := net.ParseIP(addr); ip != nil {
		canon := ip.String()
		if hasZone && zone != "" {
			return canon + "%" + zone
		}
		return canon
	}
	return s
}

func isLinuxPseudoMount(p string) bool {
	return p == "/proc" || strings.HasPrefix(p, "/proc/") ||
		p == "/sys" || strings.HasPrefix(p, "/sys/") ||
		p == "/dev" || strings.HasPrefix(p, "/dev/") ||
		p == "/run" || strings.HasPrefix(p, "/run/") ||
		strings.HasPrefix(p, "/etc/")
}

func normalizeMounts(mounts []MountInfo, osFamily string) []MountInfo {
	if len(mounts) == 0 {
		return mounts
	}
	isLinux := osFamily == "linux"
	type sizeKey struct {
		total int64
		free  int64
	}
	// First filter Linux pseudo/virtual mounts
	filtered := make([]MountInfo, 0, len(mounts))
	for _, m := range mounts {
		p := strings.TrimSpace(m.Path)
		if p == "" {
			continue
		}
		if isLinux && isLinuxPseudoMount(p) {
			continue
		}
		m.Path = p
		filtered = append(filtered, m)
	}
	if !isLinux || len(filtered) <= 1 {
		return filtered
	}
	// Deduplicate identical bind mounts sharing the exact same (total, free) capacity,
	// preferring "/" and otherwise the shortest mount path.
	bestIdx := make(map[sizeKey]int, len(filtered))
	out := make([]MountInfo, 0, len(filtered))
	for _, m := range filtered {
		if m.TotalBytes == nil || m.FreeBytes == nil || *m.TotalBytes <= 0 {
			out = append(out, m)
			continue
		}
		k := sizeKey{total: *m.TotalBytes, free: *m.FreeBytes}
		if prevIdx, exists := bestIdx[k]; exists {
			prev := out[prevIdx]
			if m.Path == "/" || (prev.Path != "/" && len(m.Path) < len(prev.Path)) {
				out[prevIdx] = m
			}
			continue
		}
		bestIdx[k] = len(out)
		out = append(out, m)
	}
	return out
}

func canonicalFileRoot(raw string) (string, bool) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", false
	}
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) {
		return strings.ToUpper(p[:1]) + `:\`, true
	}
	if p == "/" {
		return "/", true
	}
	return "", false
}

func normalizeFileRoots(fs *FilesystemInfo, osFamily string) {
	if fs == nil {
		return
	}
	isWindows := osFamily == "windows" || fs.PathSeparator == `\`
	seen := make(map[string]struct{})
	out := make([]string, 0, len(fs.FileRoots)+len(fs.Mounts))
	add := func(raw string) {
		root, ok := canonicalFileRoot(raw)
		if !ok {
			return
		}
		if isWindows && root == "/" {
			return
		}
		if !isWindows && root != "/" {
			return
		}
		if _, dup := seen[root]; dup {
			return
		}
		seen[root] = struct{}{}
		out = append(out, root)
	}
	for _, r := range fs.FileRoots {
		add(r)
	}
	if len(out) == 0 {
		for _, m := range fs.Mounts {
			add(m.Path)
		}
		if isWindows {
			if fs.WorkingDir != nil {
				add(*fs.WorkingDir)
			}
			if fs.AppRoot != nil {
				add(*fs.AppRoot)
			}
			if fs.TempDir != nil {
				add(*fs.TempDir)
			}
		} else if len(out) == 0 && (len(fs.Mounts) > 0 || fs.PathSeparator == "/" || (fs.WorkingDir != nil && strings.HasPrefix(*fs.WorkingDir, "/"))) {
			out = append(out, "/")
		}
	}
	slices.Sort(out)
	if len(out) > 0 {
		fs.FileRoots = out
	} else {
		fs.FileRoots = nil
	}
}

func dedupSort(ss []string) []string {
	if len(ss) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ss))
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

func parseVersionNumbers(lang, raw string) (int, int, int) {
	matches := reDigits.FindAllString(raw, 4)
	nums := make([]int, 0, len(matches))
	for _, m := range matches {
		if n, err := strconv.Atoi(m); err == nil {
			nums = append(nums, n)
		}
	}
	if len(nums) == 0 {
		return 1, 0, 0
	}
	// Legacy Java "1.8.0_381" -> major=8, minor=0, patch=381
	if lang == "java" && len(nums) >= 2 && nums[0] == 1 {
		maj := nums[1]
		minor, pat := 0, 0
		if len(nums) >= 3 {
			minor = nums[2]
		}
		if len(nums) >= 4 {
			pat = nums[3]
		}
		if maj < 1 {
			maj = 1
		}
		return maj, minor, pat
	}
	maj := nums[0]
	minor, pat := 0, 0
	if len(nums) >= 2 {
		minor = nums[1]
	}
	if len(nums) >= 3 {
		pat = nums[2]
	}
	if maj < 1 {
		maj = 1
	}
	return maj, minor, pat
}

func normalizeOSFamily(osFamily, osName string) string {
	l := strings.ToLower(strings.TrimSpace(osFamily))
	if validOSFamilies[l] && l != "unknown" {
		return l
	}
	n := strings.ToLower(osName)
	switch {
	case strings.Contains(n, "darwin") || strings.Contains(n, "macos") || strings.Contains(n, "mac os"):
		return "darwin"
	case strings.Contains(n, "linux"):
		return "linux"
	case strings.Contains(n, "win"):
		return "windows"
	case strings.Contains(n, "bsd"):
		return "bsd"
	default:
		return "unknown"
	}
}

func normalizeArch(raw string) string {
	l := strings.ToLower(strings.TrimSpace(raw))
	switch l {
	case "x86_64", "amd64", "x64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	case "x86", "i386", "i686", "ia32":
		return "386"
	}
	if strings.HasPrefix(l, "arm") {
		return "arm"
	}
	if l == "" {
		return "unknown"
	}
	return l
}

func normalizePlatformArch(raw string) string {
	l := strings.ToLower(strings.TrimSpace(raw))
	switch l {
	case "amd64", "x86_64", "x64":
		return "x86_64"
	case "aarch64", "arm64":
		return "aarch64"
	case "386", "x86", "i386", "i486", "i586", "i686", "ia32":
		return "x86"
	default:
		return l
	}
}

func ParseWindowsBuild(raw string) int {
	parts := strings.FieldsFunc(strings.TrimSpace(raw), func(r rune) bool {
		return r < '0' || r > '9'
	})
	numbers := make([]int, 0, len(parts))
	for _, part := range parts {
		if value, err := strconv.Atoi(part); err == nil {
			numbers = append(numbers, value)
		}
	}
	if len(numbers) == 0 {
		return 0
	}
	if len(numbers) == 1 {
		return numbers[0]
	}
	if len(numbers) >= 3 {
		return numbers[2]
	}
	return 0
}

func (s *SysInfoSnapshot) WindowsBuild() int {
	if s == nil || !strings.EqualFold(strings.TrimSpace(s.Host.OSFamily), "windows") {
		return 0
	}
	if s.Host.OSBuild != nil && *s.Host.OSBuild > 0 {
		return *s.Host.OSBuild
	}
	if s.Host.KernelVersion != nil {
		if build := ParseWindowsBuild(*s.Host.KernelVersion); build > 0 {
			return build
		}
	}
	if s.Host.OSVersion != nil {
		return ParseWindowsBuild(*s.Host.OSVersion)
	}
	return 0
}

func (s *SysInfoSnapshot) EffectiveOSArch() string {
	if s == nil {
		return ""
	}
	if s.Host.OSArch != nil && strings.TrimSpace(*s.Host.OSArch) != "" {
		return normalizePlatformArch(*s.Host.OSArch)
	}
	return normalizePlatformArch(s.Host.Arch)
}

func (s *SysInfoSnapshot) EffectivePEArch() string {
	if s == nil {
		return ""
	}
	if s.Host.PEArch != nil && strings.TrimSpace(*s.Host.PEArch) != "" {
		return normalizePlatformArch(*s.Host.PEArch)
	}
	if s.Runtime.Bitness != nil {
		switch *s.Runtime.Bitness {
		case 32:
			return "x86"
		case 64:
			return "x86_64"
		}
	}
	if s.Host.OSFamily == "windows" {
		if osArch := s.EffectiveOSArch(); osArch == "x86" || osArch == "x86_64" {
			return osArch
		}
	}
	return ""
}

func normalizeTokenPrivilegeList(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	var expanded []string
	for _, item := range items {
		for tok := range strings.SplitSeq(item, ",") {
			cleaned := SanitizeControlChars(strings.TrimSpace(tok), false)
			if cleaned != "" {
				expanded = append(expanded, cleaned)
			}
		}
	}
	return dedupSort(expanded)
}

func parseSizeStringBytes(raw string) *int64 {
	s := strings.TrimSpace(raw)
	if s == "" || s == "-1" {
		return nil
	}
	last := strings.ToLower(s[len(s)-1:])
	mult := int64(1)
	numPart := s
	switch last {
	case "g":
		mult = 1073741824
		numPart = s[:len(s)-1]
	case "m":
		mult = 1048576
		numPart = s[:len(s)-1]
	case "k":
		mult = 1024
		numPart = s[:len(s)-1]
	}
	v, err := strconv.ParseInt(strings.TrimSpace(numPart), 10, 64)
	if err != nil || v < 0 {
		return nil
	}
	res := v * mult
	return &res
}

func applyRawLinux(snap *SysInfoSnapshot) {
	rl := snap.RawLinux
	if rl == nil {
		return
	}
	// Host metrics from /proc
	if rl.LoadAvg != "" && len(snap.Host.LoadAvg) == 0 {
		parts := strings.Fields(rl.LoadAvg)
		if len(parts) >= 3 {
			l1, e1 := strconv.ParseFloat(parts[0], 64)
			l2, e2 := strconv.ParseFloat(parts[1], 64)
			l3, e3 := strconv.ParseFloat(parts[2], 64)
			if e1 == nil && e2 == nil && e3 == nil {
				snap.Host.LoadAvg = []float64{math.Round(l1*100) / 100, math.Round(l2*100) / 100, math.Round(l3*100) / 100}
			}
		}
	}
	if rl.MemInfo != "" {
		if snap.Host.TotalMemoryBytes == nil {
			if m := reMemTotal.FindStringSubmatch(rl.MemInfo); len(m) == 2 {
				if kb, err := strconv.ParseInt(m[1], 10, 64); err == nil {
					b := kb * 1024
					snap.Host.TotalMemoryBytes = &b
				}
			}
		}
		if snap.Host.FreeMemoryBytes == nil {
			if m := reMemAvail.FindStringSubmatch(rl.MemInfo); len(m) == 2 {
				if kb, err := strconv.ParseInt(m[1], 10, 64); err == nil {
					b := kb * 1024
					snap.Host.FreeMemoryBytes = &b
				}
			}
		}
	}
	if rl.Uptime != "" && snap.Host.UptimeSec == nil {
		parts := strings.Fields(rl.Uptime)
		if len(parts) >= 1 {
			if f, err := strconv.ParseFloat(parts[0], 64); err == nil && f >= 0 {
				sec := int64(f)
				snap.Host.UptimeSec = &sec
			}
		}
	}
	if rl.CPUInfo != "" && snap.Host.CPUCores == nil {
		c := strings.Count(rl.CPUInfo, "processor\t:")
		if c == 0 {
			c = strings.Count(rl.CPUInfo, "processor :")
		}
		if c > 0 {
			snap.Host.CPUCores = &c
		}
	}

	// Process metrics from /proc/self/status
	if rl.SelfStatus != "" && snap.Process != nil {
		for line := range strings.SplitSeq(rl.SelfStatus, "\n") {
			switch {
			case strings.HasPrefix(line, "PPid:") && snap.Process.PPID == nil:
				if f := strings.Fields(strings.TrimPrefix(line, "PPid:")); len(f) > 0 {
					if v, err := strconv.Atoi(f[0]); err == nil {
						snap.Process.PPID = &v
					}
				}
			case strings.HasPrefix(line, "Uid:") && snap.Process.UID == nil:
				if f := strings.Fields(strings.TrimPrefix(line, "Uid:")); len(f) > 0 {
					if v, err := strconv.Atoi(f[0]); err == nil {
						snap.Process.UID = &v
						priv := v == 0
						snap.Process.IsPrivileged = &priv
					}
				}
			case strings.HasPrefix(line, "Gid:") && snap.Process.GID == nil:
				if f := strings.Fields(strings.TrimPrefix(line, "Gid:")); len(f) > 0 {
					if v, err := strconv.Atoi(f[0]); err == nil {
						snap.Process.GID = &v
					}
				}
			}
		}
	}

	// Container / cgroup detection
	if snap.Container != nil {
		c := snap.Container
		if rl.DockerEnv {
			c.IsContainer = true
			if c.Runtime == "" || c.Runtime == "none" {
				c.Runtime = "docker"
			}
		}
		if rl.Cgroup1 != "" {
			switch {
			case strings.Contains(rl.Cgroup1, "kubepods"):
				c.IsContainer = true
				c.Runtime = "kubernetes"
				c.K8sDetected = true
			case strings.Contains(rl.Cgroup1, "docker"):
				c.IsContainer = true
				if c.Runtime == "" || c.Runtime == "none" {
					c.Runtime = "docker"
				}
			case strings.Contains(rl.Cgroup1, "containerd"):
				c.IsContainer = true
				if c.Runtime == "" || c.Runtime == "none" {
					c.Runtime = "containerd"
				}
			}
		}
		if strings.TrimSpace(rl.CgV2Max) != "" {
			v := 2
			c.CgroupVersion = &v
			if lim, err := strconv.ParseInt(strings.TrimSpace(rl.CgV2Max), 10, 64); err == nil && lim > 0 {
				c.CgroupMemLimitBytes = &lim
			}
			if cur, err := strconv.ParseInt(strings.TrimSpace(rl.CgV2Cur), 10, 64); err == nil && cur >= 0 {
				c.CgroupMemUsageBytes = &cur
			}
		} else if strings.TrimSpace(rl.CgV1Max) != "" {
			v := 1
			c.CgroupVersion = &v
			if lim, err := strconv.ParseInt(strings.TrimSpace(rl.CgV1Max), 10, 64); err == nil && lim > 0 && lim < (1<<50) {
				c.CgroupMemLimitBytes = &lim
			}
			if cur, err := strconv.ParseInt(strings.TrimSpace(rl.CgV1Cur), 10, 64); err == nil && cur >= 0 {
				c.CgroupMemUsageBytes = &cur
			}
		}
		if ns := strings.TrimSpace(rl.K8sNsFile); ns != "" && c.K8sNamespace == nil {
			c.K8sNamespace = &ns
		}
	}
}

func envLookup(env map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(env[k]); v != "" {
			return v
		}
	}
	return ""
}

func deriveDriversAndFrameworks(snap *SysInfoSnapshot) {
	if snap.Extensions == nil {
		return
	}
	ext := snap.Extensions
	drivers := append([]string(nil), ext.DBDrivers...)
	frameworks := append([]string(nil), ext.WebFrameworks...)

	switch snap.Runtime.Language {
	case "dotnet":
		for _, m := range ext.Modules {
			l := strings.ToLower(m)
			switch {
			case strings.Contains(l, "sqlclient"):
				drivers = append(drivers, "sqlserver")
			case strings.Contains(l, "mysql"):
				drivers = append(drivers, "mysql")
			case strings.Contains(l, "npgsql"):
				drivers = append(drivers, "postgresql")
			case strings.Contains(l, "oracle"):
				drivers = append(drivers, "oracle")
			case strings.Contains(l, "redis"):
				drivers = append(drivers, "redis")
			case strings.Contains(l, "mongodb"):
				drivers = append(drivers, "mongodb")
			}
			if strings.HasPrefix(l, "microsoft.aspnetcore") {
				frameworks = append(frameworks, "aspnet-core")
			} else if l == "system.web" {
				frameworks = append(frameworks, "aspnet")
			}
		}
	case "php":
		phpDB := map[string]string{
			"pdo_mysql": "mysql", "mysqli": "mysql", "mysql": "mysql",
			"pdo_pgsql": "postgresql", "pgsql": "postgresql",
			"pdo_sqlite": "sqlite", "sqlite3": "sqlite",
			"sqlsrv": "sqlserver", "pdo_sqlsrv": "sqlserver",
			"oci8": "oracle", "redis": "redis", "memcached": "memcached", "mongodb": "mongodb",
		}
		for _, m := range ext.Modules {
			if d, ok := phpDB[strings.ToLower(m)]; ok {
				drivers = append(drivers, d)
			}
		}
		if snap.Runtime.Framework != "" && snap.Runtime.Framework != "standalone" {
			frameworks = append(frameworks, snap.Runtime.Framework)
		}
	case "nodejs":
		nodeDB := map[string]string{
			"mysql": "mysql", "mysql2": "mysql", "pg": "postgresql", "postgres": "postgresql",
			"ioredis": "redis", "redis": "redis", "mongodb": "mongodb", "mongoose": "mongodb",
			"mssql": "sqlserver", "tedious": "sqlserver", "sqlite3": "sqlite", "better-sqlite3": "sqlite",
		}
		nodeFW := map[string]bool{
			"express": true, "fastify": true, "koa": true, "next": true, "@nestjs/core": true,
		}
		for _, m := range ext.Modules {
			if d, ok := nodeDB[m]; ok {
				drivers = append(drivers, d)
			}
			if nodeFW[m] {
				frameworks = append(frameworks, m)
			}
		}
		if len(frameworks) > 0 && (snap.Runtime.Framework == "" || snap.Runtime.Framework == "standalone") {
			snap.Runtime.Framework = frameworks[0]
		}
	case "asp":
		for _, m := range ext.Modules {
			if m == "ADODB.Connection" {
				drivers = append(drivers, "adodb")
			}
		}
		frameworks = append(frameworks, "classic-asp")
	}

	ext.DBDrivers = dedupSort(drivers)
	ext.WebFrameworks = dedupSort(frameworks)
	ext.DisabledFunctions = dedupSort(ext.DisabledFunctions)
	ext.Modules = dedupSort(ext.Modules)
	if ext.LoadedCount == 0 && len(ext.Modules) > 0 {
		ext.LoadedCount = len(ext.Modules)
	}
}
