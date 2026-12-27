package javagen

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPackagedJavagenWithoutJREFallsBackToHostJavaAndCustomPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script test runs on unix")
	}
	t.Setenv("NOONE_JAVAGEN_DIR", "")
	t.Setenv("MYGO_DEV", "")
	t.Setenv("MYGO_DEV_URL", "")
	t.Setenv("NOONE_JAVA_HOME", "")

	appDir := t.TempDir()
	exePath := filepath.Join(appDir, "noone")
	javagenDir := filepath.Join(appDir, "javagen")
	if err := os.MkdirAll(filepath.Join(javagenDir, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(javagenDir, cliJarName), []byte("stub-jar"), 0o644); err != nil {
		t.Fatal(err)
	}

	fakeJDK := t.TempDir()
	fakeJavaBin := filepath.Join(fakeJDK, "bin", "java")
	if err := os.MkdirAll(filepath.Dir(fakeJavaBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fakeJavaBin, []byte("#!/bin/sh\necho 'java version \"1.8.0_381\"' >&2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JAVA_HOME", fakeJDK)

	rt, err := discoverRuntimeDetailedWith(exePath, t.TempDir(), "")
	if err != nil {
		t.Fatalf("discoverRuntimeDetailedWith failed: %v", err)
	}
	if rt.dir != javagenDir || rt.javaBin != fakeJavaBin || rt.javaSource != JavaSourceEnv || rt.bundledJRE {
		t.Fatalf("unexpected runtime resolution: %+v", rt)
	}

	// Explicit custom path overrides JAVA_HOME and bundled JRE.
	customJDK := t.TempDir()
	customJavaBin := filepath.Join(customJDK, "bin", "java")
	if err := os.MkdirAll(filepath.Dir(customJavaBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(customJavaBin, []byte("#!/bin/sh\necho 'openjdk version \"17.0.12\"' >&2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	rtCustom, err := discoverRuntimeDetailedWith(exePath, t.TempDir(), customJDK)
	if err != nil {
		t.Fatalf("discoverRuntimeDetailedWith custom failed: %v", err)
	}
	if rtCustom.javaBin != customJavaBin || rtCustom.javaSource != JavaSourceCustom {
		t.Fatalf("unexpected custom runtime: %+v", rtCustom)
	}

	// Invalid explicit custom path must fail loudly instead of silently falling back.
	_, err = discoverRuntimeDetailedWith(exePath, t.TempDir(), filepath.Join(t.TempDir(), "does-not-exist"))
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable for broken configured java path, got %v", err)
	}
}

func TestRunnerOmitsJPMSFlagsForJDK8AndIncludesForJDK17(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script test runs on unix")
	}

	makeRuntime := func(t *testing.T, releaseVersion string) (string, string) {
		t.Helper()
		dir := t.TempDir()
		jreDir := filepath.Join(dir, "jre")
		jreBin := filepath.Join(jreDir, "bin")
		libDir := filepath.Join(dir, "lib")
		if err := os.MkdirAll(jreBin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(libDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, cliJarName), []byte("stub-jar"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(libDir, "dep.jar"), []byte("stub-dep"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(jreDir, "release"), []byte("JAVA_VERSION=\""+releaseVersion+"\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		argsFile := filepath.Join(dir, "captured-args.txt")
		catalogResp, _ := json.Marshal(serverCatalogResponse{
			SchemaVersion: SchemaVersion,
			Servers: []ServerCatalogEntry{
				{Name: "Tomcat", MinimumTargetJREVersion: 50, ShellTypes: []string{"Filter"}},
			},
		})
		script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + argsFile + "'\nprintf '%s\\n' '" + string(catalogResp) + "'\n"
		if err := os.WriteFile(filepath.Join(jreBin, "java"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		writeValidManifest(t, dir)
		return dir, argsFile
	}

	t.Run("JDK 8 omits --add-exports and --add-opens", func(t *testing.T) {
		dir, argsFile := makeRuntime(t, "1.8.0_381")
		t.Setenv("NOONE_JAVAGEN_DIR", dir)
		r := NewRunner()
		st := r.Status()
		if !st.Available || st.JavaMajor != 8 || st.JavaVersion != "1.8.0_381" || !st.BundledJRE {
			t.Fatalf("unexpected JDK 8 status: %+v", st)
		}
		if _, err := r.ServerCatalog(context.Background()); err != nil {
			t.Fatalf("ServerCatalog on JDK 8: %v", err)
		}
		rawArgs, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(rawArgs), "--add-exports") || strings.Contains(string(rawArgs), "--add-opens") {
			t.Fatalf("JDK 8 must not receive JPMS module flags, got:\n%s", string(rawArgs))
		}
	})

	t.Run("JDK 17 includes --add-exports and --add-opens", func(t *testing.T) {
		dir, argsFile := makeRuntime(t, "17.0.13")
		t.Setenv("NOONE_JAVAGEN_DIR", dir)
		r := NewRunner()
		st := r.Status()
		if !st.Available || st.JavaMajor != 17 {
			t.Fatalf("unexpected JDK 17 status: %+v", st)
		}
		if _, err := r.ServerCatalog(context.Background()); err != nil {
			t.Fatalf("ServerCatalog on JDK 17: %v", err)
		}
		rawArgs, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(rawArgs), "--add-exports") || !strings.Contains(string(rawArgs), "--add-opens") {
			t.Fatalf("JDK 17 must receive JPMS module flags, got:\n%s", string(rawArgs))
		}
	})
}

func TestValidateJavaPathRealAndInvalid(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script test runs on unix")
	}
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	javaBin := filepath.Join(binDir, "java")
	if err := os.WriteFile(javaBin, []byte("#!/bin/sh\necho 'openjdk version \"21.0.5\" 2024-10-15' >&2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	resolved, ver, major, err := ValidateJavaPath(context.Background(), dir)
	if err != nil {
		t.Fatalf("ValidateJavaPath valid JDK home failed: %v", err)
	}
	if resolved != javaBin || ver != "21.0.5" || major != 21 {
		t.Fatalf("unexpected ValidateJavaPath result: bin=%q ver=%q major=%d", resolved, ver, major)
	}

	oldDir := t.TempDir()
	oldBin := filepath.Join(oldDir, "java")
	if err := os.WriteFile(oldBin, []byte("#!/bin/sh\necho 'java version \"1.7.0_80\"' >&2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ValidateJavaPath(context.Background(), oldBin); err == nil {
		t.Fatalf("expected JDK 7 to be rejected")
	}
}

func TestResolveAndValidateRejectNonJavaExecutableWithoutExecution(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script test runs on unix")
	}
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "release"), []byte("JAVA_VERSION=\"17.0.12\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	markerFile := filepath.Join(dir, "invoked.marker")
	inertTool := filepath.Join(binDir, "not-java")
	script := "#!/bin/sh\nprintf 'invoked_with:%s\\n' \"$*\" > '" + markerFile + "'\nexit 1\n"
	if err := os.WriteFile(inertTool, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := ResolveJavaExecutable(inertTool); err == nil {
		t.Fatalf("expected ResolveJavaExecutable to reject non-java filename %q", inertTool)
	}
	if _, _, _, err := ValidateJavaPath(context.Background(), inertTool); err == nil {
		t.Fatalf("expected ValidateJavaPath to reject non-java filename %q", inertTool)
	}
	if _, err := os.Stat(markerFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("non-java executable must not be invoked, marker stat err=%v", err)
	}
}

func TestValidateJavaPathRejectsFailingShebangScriptEvenWithReleaseFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script test runs on unix")
	}
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "release"), []byte("JAVA_VERSION=\"17.0.12\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeJava := filepath.Join(binDir, "java")
	if err := os.WriteFile(fakeJava, []byte("#!/bin/sh\necho 'not a jvm' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, _, _, err := ValidateJavaPath(context.Background(), fakeJava); err == nil {
		t.Fatalf("expected ValidateJavaPath to reject failing java shebang script even when sibling release file exists")
	}
}

func TestValidateJavaPathAcceptsJavaSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink test runs on unix")
	}
	dir := t.TempDir()
	targetBin := filepath.Join(dir, "real-jvm-bin")
	if err := os.WriteFile(targetBin, []byte("#!/bin/sh\necho 'openjdk version \"17.0.12\"' >&2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkBin := filepath.Join(dir, "java")
	if err := os.Symlink(targetBin, linkBin); err != nil {
		t.Fatal(err)
	}

	resolved, ver, major, err := ValidateJavaPath(context.Background(), linkBin)
	if err != nil {
		t.Fatalf("ValidateJavaPath symlink named java failed: %v", err)
	}
	if resolved != linkBin || ver != "17.0.12" || major != 17 {
		t.Fatalf("unexpected symlink validation result: bin=%q ver=%q major=%d", resolved, ver, major)
	}
}

func TestIsJavaExecutableNameForOS(t *testing.T) {
	cases := []struct {
		name string
		goos string
		want bool
	}{
		{name: "java", goos: "linux", want: true},
		{name: "java", goos: "darwin", want: true},
		{name: "JAVA", goos: "linux", want: false},
		{name: "java.exe", goos: "linux", want: false},
		{name: "sh", goos: "linux", want: false},
		{name: "java.exe", goos: "windows", want: true},
		{name: "JAVA.EXE", goos: "windows", want: true},
		{name: "Java.exe", goos: "windows", want: true},
		{name: "java", goos: "windows", want: false},
		{name: "cmd.exe", goos: "windows", want: false},
	}
	for _, tc := range cases {
		if got := isJavaExecutableNameForOS(tc.name, tc.goos); got != tc.want {
			t.Errorf("isJavaExecutableNameForOS(%q, %q) = %v, want %v", tc.name, tc.goos, got, tc.want)
		}
	}
}

func TestRealHostJDK8RunsJavagenCLIIfAvailable(t *testing.T) {
	const hostJDK8 = "/Library/Java/JavaVirtualMachines/jdk-1.8.jdk/Contents/Home"
	if !isRegularFile(filepath.Join(hostJDK8, "bin", "java")) {
		t.Skip("host JDK 8 not installed")
	}
	repoJavagen := filepath.Join("..", "..", "build", "javagen")
	if !isRegularFile(filepath.Join(repoJavagen, cliJarName)) {
		t.Skip("build/javagen not staged")
	}
	t.Setenv("NOONE_JAVAGEN_DIR", repoJavagen)
	r := NewRunner()
	r.SetConfiguredJavaPath(hostJDK8)
	st := r.StatusWithCatalogs(context.Background())
	if !st.Available || st.JavaMajor != 8 || st.JavaSource != JavaSourceCustom {
		t.Fatalf("expected real host JDK 8 to run javagen, got: %+v", st)
	}
	if len(st.Servers) == 0 || len(st.Packers) == 0 || st.ServersError != "" || st.PackersError != "" {
		t.Fatalf("expected real catalogs from host JDK 8, got servers=%d packers=%d errs=(%q, %q)", len(st.Servers), len(st.Packers), st.ServersError, st.PackersError)
	}
}

func TestDiscoverRuntimeResolvesSymlinkedExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink executable test is Unix-only")
	}
	t.Setenv("NOONE_JAVAGEN_DIR", "")
	tmp := t.TempDir()
	shareDir := filepath.Join(tmp, "share", "noone")
	binDir := filepath.Join(tmp, "bin")
	javagenDir := filepath.Join(shareDir, "javagen")
	if err := os.MkdirAll(javagenDir, 0o755); err != nil {
		t.Fatalf("mkdir javagen: %v", err)
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	realBin := filepath.Join(shareDir, "noone")
	if err := os.WriteFile(realBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write real bin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(javagenDir, cliJarName), []byte("jar"), 0o644); err != nil {
		t.Fatalf("write jar: %v", err)
	}
	linkBin := filepath.Join(binDir, "noone")
	if err := os.Symlink(realBin, linkBin); err != nil {
		t.Fatalf("symlink bin: %v", err)
	}

	fakeJDKDir := filepath.Join(tmp, "jdk17")
	if err := os.MkdirAll(filepath.Join(fakeJDKDir, "bin"), 0o755); err != nil {
		t.Fatalf("mkdir fake jdk: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fakeJDKDir, "bin", "java"), []byte("#!/bin/sh\necho 'openjdk version \"17.0.10\"' >&2\n"), 0o755); err != nil {
		t.Fatalf("write fake java: %v", err)
	}

	rt, err := discoverRuntimeDetailedWith(linkBin, tmp, fakeJDKDir)
	if err != nil {
		t.Fatalf("discoverRuntimeDetailedWith symlinked exe failed: %v", err)
	}
	expectedDir, _ := filepath.EvalSymlinks(javagenDir)
	gotDir, _ := filepath.EvalSymlinks(rt.dir)
	if gotDir != expectedDir {
		t.Fatalf("discovered dir = %q, want %q", gotDir, expectedDir)
	}
}
