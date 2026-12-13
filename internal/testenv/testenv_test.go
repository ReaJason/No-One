package testenv_test

import (
	"os"
	"strings"
	"testing"

	"noone/internal/testenv"
)

func TestApplyIsolatesDirsAndClearsHostEnv(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:7890")
	t.Setenv("http_proxy", "http://127.0.0.1:7890")
	t.Setenv("NOONE_JAVAGEN_DIR", "/host/javagen")
	t.Setenv("JAVA_HOME", "/host/jdk")
	t.Setenv("MYGO_DEV", "1")
	t.Setenv("MYGO_DEV_URL", "http://127.0.0.1:5173")
	t.Setenv("MYGO_ENV", "development")

	root := testenv.Apply(t)

	for _, key := range testenv.DirEnvVars() {
		got := os.Getenv(key)
		if !strings.HasPrefix(got, root) {
			t.Errorf("%s = %q, want path under %q", key, got, root)
			continue
		}
		info, err := os.Stat(got)
		if err != nil || !info.IsDir() {
			t.Errorf("%s dir %q not created: err=%v", key, got, err)
		}
	}

	for _, key := range testenv.ClearedEnvVars() {
		if val, ok := os.LookupEnv(key); ok {
			t.Errorf("%s = %q, want unset", key, val)
		}
	}
}
