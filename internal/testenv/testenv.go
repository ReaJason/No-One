package testenv

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

type dirSpec struct {
	envKey string
	subdir string
}

var dirSpecs = []dirSpec{
	{envKey: "HOME", subdir: "home"},
	{envKey: "USERPROFILE", subdir: "home"},
	{envKey: "XDG_CONFIG_HOME", subdir: "xdg-config"},
	{envKey: "XDG_DATA_HOME", subdir: "xdg-data"},
	{envKey: "XDG_CACHE_HOME", subdir: "xdg-cache"},
	{envKey: "APPDATA", subdir: "appdata"},
	{envKey: "LOCALAPPDATA", subdir: "localappdata"},
}

var clearedEnvVars = []string{
	"HTTP_PROXY",
	"HTTPS_PROXY",
	"ALL_PROXY",
	"NO_PROXY",
	"http_proxy",
	"https_proxy",
	"all_proxy",
	"no_proxy",
	"NOONE_JAVAGEN_DIR",
	"JAVA_HOME",
	"MYGO_DEV",
	"MYGO_DEV_URL",
	"MYGO_ENV",
	"MYGO_GENERATE",
}

func ClearedEnvVars() []string {
	out := make([]string, len(clearedEnvVars))
	copy(out, clearedEnvVars)
	return out
}

func DirEnvVars() []string {
	out := make([]string, len(dirSpecs))
	for i, spec := range dirSpecs {
		out[i] = spec.envKey
	}
	return out
}

func prepareDirs(root string) (map[string]string, error) {
	resolved := make(map[string]string, len(dirSpecs))
	for _, spec := range dirSpecs {
		dir := filepath.Join(root, spec.subdir)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create isolated dir %s (%s): %w", spec.envKey, dir, err)
		}
		resolved[spec.envKey] = dir
	}
	return resolved, nil
}

// RunMain isolates user directories, proxy variables, and runtime discovery variables
// before any test runs so net/http proxy caching and developer shell state cannot leak into tests.
func RunMain(m *testing.M) int {
	root, err := os.MkdirTemp("", "noone-testenv-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "testenv: create temp root: %v\n", err)
		return 1
	}
	defer func() {
		_ = os.RemoveAll(root)
	}()

	dirs, err := prepareDirs(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "testenv: %v\n", err)
		return 1
	}
	for _, spec := range dirSpecs {
		if err := os.Setenv(spec.envKey, dirs[spec.envKey]); err != nil {
			fmt.Fprintf(os.Stderr, "testenv: set %s: %v\n", spec.envKey, err)
			return 1
		}
	}
	for _, key := range clearedEnvVars {
		if err := os.Unsetenv(key); err != nil {
			fmt.Fprintf(os.Stderr, "testenv: unset %s: %v\n", key, err)
			return 1
		}
	}

	return m.Run()
}

func Apply(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dirs, err := prepareDirs(root)
	if err != nil {
		t.Fatalf("testenv.Apply: %v", err)
	}
	for _, spec := range dirSpecs {
		t.Setenv(spec.envKey, dirs[spec.envKey])
	}
	for _, key := range clearedEnvVars {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("testenv.Apply unset %s: %v", key, err)
		}
	}
	return root
}
