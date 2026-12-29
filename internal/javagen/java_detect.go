package javagen

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	JavaSourceCustom  = "custom"
	JavaSourceBundled = "bundled"
	JavaSourceEnv     = "env"
	JavaSourceSystem  = "system"

	minSupportedJavaMajor = 8
	javaProbeTimeout      = 4 * time.Second
)

var (
	reReleaseJavaVersion = regexp.MustCompile(`(?m)^JAVA_VERSION="([^"]+)"`)
	reJavaVersionQuoted  = regexp.MustCompile(`version\s+"([^"]+)"`)
	reJavaVersionPlain   = regexp.MustCompile(`\b(?:openjdk|java)\s+(\d+(?:\.\d+)*)`)
)

type javaVersionInfo struct {
	Version string
	Major   int
}

func javaExecutableName() string {
	if runtime.GOOS == "windows" {
		return "java.exe"
	}
	return "java"
}

func isJavaExecutableName(name string) bool {
	return isJavaExecutableNameForOS(name, runtime.GOOS)
}

func isJavaExecutableNameForOS(name, goos string) bool {
	if goos == "windows" {
		return strings.EqualFold(name, "java.exe")
	}
	return name == "java"
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func ResolveJavaExecutable(rawPath string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", fmt.Errorf("java path is empty")
	}
	cleaned := filepath.Clean(trimmed)
	info, err := os.Stat(cleaned)
	if err != nil {
		return "", fmt.Errorf("java path %q is not accessible: %w", trimmed, err)
	}
	javaExe := javaExecutableName()
	if !info.IsDir() {
		if !isJavaExecutableName(filepath.Base(cleaned)) {
			return "", fmt.Errorf("java path %q must point to a %s executable or JDK directory", trimmed, javaExe)
		}
		return cleaned, nil
	}
	candidates := []string{
		filepath.Join(cleaned, "bin", javaExe),
		filepath.Join(cleaned, "Contents", "Home", "bin", javaExe),
		filepath.Join(cleaned, "jre", "bin", javaExe),
		filepath.Join(cleaned, javaExe),
	}
	for _, cand := range candidates {
		if isRegularFile(cand) {
			return cand, nil
		}
	}
	return "", fmt.Errorf("no %s executable found under %q", javaExe, trimmed)
}

func parseJavaMajor(rawVersion string) int {
	v := strings.TrimSpace(rawVersion)
	if v == "" {
		return 0
	}
	v = strings.TrimPrefix(v, "v")
	if rest, ok := strings.CutPrefix(v, "1."); ok {
		digits := takeLeadingDigits(rest)
		if n, err := strconv.Atoi(digits); err == nil {
			return n
		}
		return 0
	}
	digits := takeLeadingDigits(v)
	if n, err := strconv.Atoi(digits); err == nil {
		return n
	}
	return 0
}

func takeLeadingDigits(s string) string {
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	return s[:end]
}

func parseJavaVersionOutput(output string) (string, int) {
	if m := reJavaVersionQuoted.FindStringSubmatch(output); len(m) == 2 {
		ver := strings.TrimSpace(m[1])
		return ver, parseJavaMajor(ver)
	}
	if m := reJavaVersionPlain.FindStringSubmatch(output); len(m) == 2 {
		ver := strings.TrimSpace(m[1])
		return ver, parseJavaMajor(ver)
	}
	return "", 0
}

func readJavaReleaseVersion(javaBin string) (string, int, bool) {
	releasePath := filepath.Join(filepath.Dir(javaBin), "..", "release")
	data, err := os.ReadFile(releasePath)
	if err != nil {
		return "", 0, false
	}
	m := reReleaseJavaVersion.FindSubmatch(data)
	if len(m) != 2 {
		return "", 0, false
	}
	ver := strings.TrimSpace(string(m[1]))
	major := parseJavaMajor(ver)
	if major <= 0 {
		return "", 0, false
	}
	return ver, major, true
}

func isShebangScript(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [2]byte
	n, err := f.Read(hdr[:])
	return err == nil && n == 2 && hdr[0] == '#' && hdr[1] == '!'
}

func probeJavaVersionExec(ctx context.Context, javaBin string) (string, int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, javaProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, javaBin, "-version")
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text != "" {
			return "", 0, fmt.Errorf("execute %s -version: %s (%w)", javaBin, text, err)
		}
		return "", 0, fmt.Errorf("execute %s -version: %w", javaBin, err)
	}
	ver, major := parseJavaVersionOutput(text)
	if major <= 0 {
		return "", 0, fmt.Errorf("unable to parse Java version from %s -version output: %q", javaBin, text)
	}
	return ver, major, nil
}

// ValidateJavaPath resolves rawPath to a Java binary, probes its version, and enforces JDK 8+.
func ValidateJavaPath(ctx context.Context, rawPath string) (resolvedBin, versionStr string, major int, err error) {
	resolvedBin, err = ResolveJavaExecutable(rawPath)
	if err != nil {
		return "", "", 0, err
	}
	if ver, maj, ok := readJavaReleaseVersion(resolvedBin); ok {
		if maj < minSupportedJavaMajor {
			return "", "", 0, fmt.Errorf("java %s at %q is unsupported (JDK %d+ is required)", ver, resolvedBin, minSupportedJavaMajor)
		}
		execVer, execMaj, execErr := probeJavaVersionExec(ctx, resolvedBin)
		if execErr != nil {
			return "", "", 0, execErr
		}
		if execMaj < minSupportedJavaMajor {
			return "", "", 0, fmt.Errorf("java %s at %q is unsupported (JDK %d+ is required)", execVer, resolvedBin, minSupportedJavaMajor)
		}
		return resolvedBin, ver, execMaj, nil
	}
	ver, major, err := probeJavaVersionExec(ctx, resolvedBin)
	if err != nil {
		return "", "", 0, err
	}
	if major < minSupportedJavaMajor {
		return "", "", 0, fmt.Errorf("java %s at %q is unsupported (JDK %d+ is required)", ver, resolvedBin, minSupportedJavaMajor)
	}
	return resolvedBin, ver, major, nil
}

func (r *Runner) detectJavaVersionCached(ctx context.Context, javaBin string) (javaVersionInfo, error) {
	info, err := os.Stat(javaBin)
	if err != nil {
		return javaVersionInfo{}, err
	}
	cacheKey := fmt.Sprintf("%s|%d|%d", javaBin, info.Size(), info.ModTime().UnixNano())
	r.javaVerMu.Lock()
	if cached, ok := r.javaVerCache[cacheKey]; ok {
		r.javaVerMu.Unlock()
		return cached, nil
	}
	r.javaVerMu.Unlock()

	var detected javaVersionInfo
	if ver, major, ok := readJavaReleaseVersion(javaBin); ok {
		detected = javaVersionInfo{Version: ver, Major: major}
	} else if isShebangScript(javaBin) {
		// Preserve compatibility with POSIX test stubs that expect CLI payload args instead of -version.
		detected = javaVersionInfo{Version: "", Major: 0}
	} else {
		ver, major, probeErr := probeJavaVersionExec(ctx, javaBin)
		if probeErr != nil {
			return javaVersionInfo{}, probeErr
		}
		detected = javaVersionInfo{Version: ver, Major: major}
	}

	r.javaVerMu.Lock()
	if r.javaVerCache == nil {
		r.javaVerCache = make(map[string]javaVersionInfo)
	}
	r.javaVerCache[cacheKey] = detected
	r.javaVerMu.Unlock()
	return detected, nil
}

func findSystemJavaWithSource(javaExe string) (string, string, bool) {
	for _, envName := range []string{"NOONE_JAVA_HOME", "JAVA_HOME"} {
		if javaHome := strings.TrimSpace(os.Getenv(envName)); javaHome != "" {
			if resolved, err := ResolveJavaExecutable(javaHome); err == nil {
				return resolved, JavaSourceEnv, true
			}
		}
	}
	if cand, ok := findOSInstalledJava(javaExe); ok {
		return cand, JavaSourceSystem, true
	}
	if pathJava, err := exec.LookPath(javaExe); err == nil {
		cleanPath := filepath.Clean(pathJava)
		// Avoid Apple's /usr/bin/java stub when /usr/libexec/java_home did not locate a JVM.
		if runtime.GOOS != "darwin" || cleanPath != "/usr/bin/java" {
			return cleanPath, JavaSourceSystem, true
		}
	}
	return "", "", false
}

func findOSInstalledJava(javaExe string) (string, bool) {
	homeDir, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "darwin":
		if cand, ok := macOSJavaHomeBin(); ok {
			return cand, true
		}
		patterns := []string{
			"/Library/Java/JavaVirtualMachines/*/Contents/Home/bin/" + javaExe,
			"/opt/homebrew/opt/openjdk*/libexec/openjdk.jdk/Contents/Home/bin/" + javaExe,
			"/usr/local/opt/openjdk*/libexec/openjdk.jdk/Contents/Home/bin/" + javaExe,
		}
		if homeDir != "" {
			patterns = append(patterns,
				filepath.Join(homeDir, "Library", "Java", "JavaVirtualMachines", "*", "Contents", "Home", "bin", javaExe),
				filepath.Join(homeDir, ".sdkman", "candidates", "java", "current", "bin", javaExe),
				filepath.Join(homeDir, ".jdks", "*", "Contents", "Home", "bin", javaExe),
				filepath.Join(homeDir, ".jdks", "*", "bin", javaExe),
			)
		}
		return firstMatchingJavaGlob(patterns)
	case "windows":
		var patterns []string
		for _, rootEnv := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			root := strings.TrimSpace(os.Getenv(rootEnv))
			if root == "" {
				continue
			}
			patterns = append(patterns,
				filepath.Join(root, "Eclipse Adoptium", "*", "bin", javaExe),
				filepath.Join(root, "Java", "*", "bin", javaExe),
				filepath.Join(root, "Microsoft", "jdk-*", "bin", javaExe),
				filepath.Join(root, "BellSoft", "*", "bin", javaExe),
				filepath.Join(root, "Programs", "Eclipse Adoptium", "*", "bin", javaExe),
			)
		}
		if homeDir != "" {
			patterns = append(patterns, filepath.Join(homeDir, ".jdks", "*", "bin", javaExe))
		}
		return firstMatchingJavaGlob(patterns)
	default:
		patterns := []string{
			"/usr/lib/jvm/*/bin/" + javaExe,
		}
		if homeDir != "" {
			patterns = append(patterns,
				filepath.Join(homeDir, ".sdkman", "candidates", "java", "current", "bin", javaExe),
				filepath.Join(homeDir, ".jdks", "*", "bin", javaExe),
			)
		}
		return firstMatchingJavaGlob(patterns)
	}
}

func macOSJavaHomeBin() (string, bool) {
	if !isRegularFile("/usr/libexec/java_home") {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/libexec/java_home").Output()
	if err != nil {
		return "", false
	}
	home := strings.TrimSpace(string(out))
	if home == "" {
		return "", false
	}
	cand := filepath.Join(home, "bin", "java")
	if isRegularFile(cand) {
		return cand, true
	}
	return "", false
}

func firstMatchingJavaGlob(patterns []string) (string, bool) {
	for _, pat := range patterns {
		matches, err := filepath.Glob(pat)
		if err != nil || len(matches) == 0 {
			continue
		}
		slices.SortFunc(matches, func(a, b string) int {
			return cmp.Compare(b, a)
		})
		for _, match := range matches {
			if isRegularFile(match) {
				return filepath.Clean(match), true
			}
		}
	}
	return "", false
}
