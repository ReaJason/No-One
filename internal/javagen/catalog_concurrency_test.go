package javagen

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func serverCatalogJSON(servers []ServerCatalogEntry) string {
	raw, _ := json.Marshal(serverCatalogResponse{
		SchemaVersion: SchemaVersion,
		Servers:       servers,
	})
	return string(raw)
}

func waitForFile(tb testing.TB, path string, timeout time.Duration) {
	tb.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	tb.Fatalf("timed out waiting for %s", path)
}

func setupMockJavagenDirTB(tb testing.TB, scriptBody string) string {
	tb.Helper()
	if runtime.GOOS == "windows" {
		tb.Skip("mock POSIX script test runs on unix")
	}
	dir := tb.TempDir()
	jreBin := filepath.Join(dir, "jre", "bin")
	libDir := filepath.Join(dir, "lib")
	if err := os.MkdirAll(jreBin, 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, cliJarName), []byte("stub-jar"), 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "dep.jar"), []byte("stub-dep-jar"), 0o644); err != nil {
		tb.Fatal(err)
	}
	javaPath := filepath.Join(jreBin, "java")
	if err := os.WriteFile(javaPath, []byte("#!/bin/sh\n"+scriptBody+"\n"), 0o755); err != nil {
		tb.Fatal(err)
	}
	connSHA, err := expectedConnectorSHA256()
	if err != nil {
		tb.Fatal(err)
	}
	jarSHA, err := fileSHA256Hex(filepath.Join(dir, cliJarName))
	if err != nil {
		tb.Fatal(err)
	}
	depSHA, err := fileSHA256Hex(filepath.Join(libDir, "dep.jar"))
	if err != nil {
		tb.Fatal(err)
	}
	mf := Manifest{
		Version:         "1.0.0",
		SchemaVersion:   SchemaVersion,
		JarSHA256:       jarSHA,
		ConnectorSHA256: connSHA,
		LibsSHA256:      map[string]string{"dep.jar": depSHA},
	}
	raw, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, manifestName), raw, 0o644); err != nil {
		tb.Fatal(err)
	}
	tb.Setenv("NOONE_JAVAGEN_DIR", dir)
	return dir
}

func TestInvalidateCatalogCacheDoesNotBlockOnInFlightSubprocess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock POSIX script test runs on unix")
	}

	tmp := t.TempDir()
	packerStarted := filepath.Join(tmp, "packer.started")
	serverStarted := filepath.Join(tmp, "server.started")
	releaseFile := filepath.Join(tmp, "release")
	stalePacker := packerCatalogJSON([]PackerCategory{{Name: "StalePacker"}})
	freshPacker := packerCatalogJSON([]PackerCategory{{Name: "FreshPacker"}})
	staleServer := serverCatalogJSON([]ServerCatalogEntry{{Name: "StaleTomcat", MinimumTargetJREVersion: 50, ShellTypes: []string{"Filter"}}})
	freshServer := serverCatalogJSON([]ServerCatalogEntry{{Name: "FreshTomcat", MinimumTargetJREVersion: 50, ShellTypes: []string{"Filter"}}})

	script := strings.Join([]string{
		"mode=''",
		"for arg in \"$@\"; do",
		"  if [ \"$arg\" = '" + packerCatalogFlag + "' ]; then mode=packers; fi",
		"  if [ \"$arg\" = '" + serverCatalogFlag + "' ]; then mode=servers; fi",
		"done",
		"if [ \"$mode\" = 'packers' ]; then",
		"  if [ ! -f \"" + packerStarted + "\" ]; then",
		"    : > \"" + packerStarted + "\"",
		"    while [ ! -f \"" + releaseFile + "\" ]; do sleep 0.01; done",
		"    printf '%s\\n' '" + stalePacker + "'",
		"  else",
		"    printf '%s\\n' '" + freshPacker + "'",
		"  fi",
		"elif [ \"$mode\" = 'servers' ]; then",
		"  if [ ! -f \"" + serverStarted + "\" ]; then",
		"    : > \"" + serverStarted + "\"",
		"    while [ ! -f \"" + releaseFile + "\" ]; do sleep 0.01; done",
		"    printf '%s\\n' '" + staleServer + "'",
		"  else",
		"    printf '%s\\n' '" + freshServer + "'",
		"  fi",
		"fi",
	}, "\n")
	setupMockJavagenDir(t, script)

	runner := NewRunner()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = runner.PackerCatalog(t.Context())
	}()
	go func() {
		defer wg.Done()
		_, _ = runner.ServerCatalog(t.Context())
	}()

	waitForFile(t, packerStarted, 5*time.Second)
	waitForFile(t, serverStarted, 5*time.Second)

	start := time.Now()
	runner.InvalidateCatalogCache()
	elapsed := time.Since(start)
	if elapsed >= 50*time.Millisecond {
		t.Fatalf("InvalidateCatalogCache blocked for %s while catalog subprocesses were active (want < 50ms)", elapsed)
	}

	if err := os.WriteFile(releaseFile, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	wg.Wait()

	packers, err := runner.PackerCatalog(t.Context())
	if err != nil {
		t.Fatalf("PackerCatalog after invalidation failed: %v", err)
	}
	if len(packers) != 1 || packers[0].Name != "FreshPacker" {
		t.Fatalf("stale packer catalog populated cache after invalidation: %+v", packers)
	}

	servers, err := runner.ServerCatalog(t.Context())
	if err != nil {
		t.Fatalf("ServerCatalog after invalidation failed: %v", err)
	}
	if len(servers) != 1 || servers[0].Name != "FreshTomcat" {
		t.Fatalf("stale server catalog populated cache after invalidation: %+v", servers)
	}
}

func TestCatalogCancellationImmediateWhileLoadInProgress(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock POSIX script test runs on unix")
	}

	tmp := t.TempDir()
	packerStarted := filepath.Join(tmp, "packer.started")
	serverStarted := filepath.Join(tmp, "server.started")
	releaseFile := filepath.Join(tmp, "release")
	packerPayload := packerCatalogJSON([]PackerCategory{{Name: "JSP"}})
	serverPayload := serverCatalogJSON([]ServerCatalogEntry{{Name: "Tomcat", MinimumTargetJREVersion: 50, ShellTypes: []string{"Filter"}}})

	script := strings.Join([]string{
		"mode=''",
		"for arg in \"$@\"; do",
		"  if [ \"$arg\" = '" + packerCatalogFlag + "' ]; then mode=packers; fi",
		"  if [ \"$arg\" = '" + serverCatalogFlag + "' ]; then mode=servers; fi",
		"done",
		"if [ \"$mode\" = 'packers' ]; then",
		"  : > \"" + packerStarted + "\"",
		"  while [ ! -f \"" + releaseFile + "\" ]; do sleep 0.01; done",
		"  printf '%s\\n' '" + packerPayload + "'",
		"elif [ \"$mode\" = 'servers' ]; then",
		"  : > \"" + serverStarted + "\"",
		"  while [ ! -f \"" + releaseFile + "\" ]; do sleep 0.01; done",
		"  printf '%s\\n' '" + serverPayload + "'",
		"fi",
	}, "\n")
	setupMockJavagenDir(t, script)

	runner := NewRunner()

	// Start first callers with cancelable contexts so we can also verify canceling
	// the first caller does not abort a waiting caller sharing the same flight.
	firstPackerCtx, cancelFirstPacker := context.WithCancel(t.Context())
	defer cancelFirstPacker()
	firstServerCtx, cancelFirstServer := context.WithCancel(t.Context())
	defer cancelFirstServer()

	firstPackerErr := make(chan error, 1)
	firstServerErr := make(chan error, 1)
	go func() {
		_, err := runner.PackerCatalog(firstPackerCtx)
		firstPackerErr <- err
	}()
	go func() {
		_, err := runner.ServerCatalog(firstServerCtx)
		firstServerErr <- err
	}()

	waitForFile(t, packerStarted, 5*time.Second)
	waitForFile(t, serverStarted, 5*time.Second)

	// 1. A second caller with an already-canceled context returns context.Canceled immediately.
	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()

	start := time.Now()
	_, err := runner.PackerCatalog(canceledCtx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("PackerCatalog with canceled context: got %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed >= 50*time.Millisecond {
		t.Fatalf("PackerCatalog with canceled context blocked for %s", elapsed)
	}

	start = time.Now()
	_, err = runner.ServerCatalog(canceledCtx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ServerCatalog with canceled context: got %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed >= 50*time.Millisecond {
		t.Fatalf("ServerCatalog with canceled context blocked for %s", elapsed)
	}

	// 2. A waiting caller that cancels mid-flight returns context.Canceled immediately.
	midPackerCtx, cancelMidPacker := context.WithCancel(t.Context())
	midPackerDone := make(chan error, 1)
	go func() {
		_, callErr := runner.PackerCatalog(midPackerCtx)
		midPackerDone <- callErr
	}()
	time.Sleep(15 * time.Millisecond)
	cancelMidPacker()
	select {
	case callErr := <-midPackerDone:
		if !errors.Is(callErr, context.Canceled) {
			t.Fatalf("mid-wait canceled PackerCatalog: got %v, want context.Canceled", callErr)
		}
	case <-time.After(50 * time.Millisecond):
		t.Fatal("mid-wait canceled PackerCatalog did not return immediately")
	}

	// 3. A healthy follower joins both flights; canceling the first callers must not abort the followers.
	followerPackerDone := make(chan error, 1)
	followerServerDone := make(chan error, 1)
	go func() {
		cats, callErr := runner.PackerCatalog(t.Context())
		if callErr == nil && (len(cats) != 1 || cats[0].Name != "JSP") {
			callErr = errors.New("unexpected packer catalog")
		}
		followerPackerDone <- callErr
	}()
	go func() {
		srvs, callErr := runner.ServerCatalog(t.Context())
		if callErr == nil && (len(srvs) != 1 || srvs[0].Name != "Tomcat") {
			callErr = errors.New("unexpected server catalog")
		}
		followerServerDone <- callErr
	}()
	time.Sleep(15 * time.Millisecond)

	cancelFirstPacker()
	cancelFirstServer()
	select {
	case callErr := <-firstPackerErr:
		if !errors.Is(callErr, context.Canceled) {
			t.Fatalf("first PackerCatalog after cancel: got %v, want context.Canceled", callErr)
		}
	case <-time.After(50 * time.Millisecond):
		t.Fatal("first PackerCatalog did not return immediately on cancel")
	}
	select {
	case callErr := <-firstServerErr:
		if !errors.Is(callErr, context.Canceled) {
			t.Fatalf("first ServerCatalog after cancel: got %v, want context.Canceled", callErr)
		}
	case <-time.After(50 * time.Millisecond):
		t.Fatal("first ServerCatalog did not return immediately on cancel")
	}

	if err := os.WriteFile(releaseFile, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	if callErr := <-followerPackerDone; callErr != nil {
		t.Fatalf("follower PackerCatalog failed after first caller canceled: %v", callErr)
	}
	if callErr := <-followerServerDone; callErr != nil {
		t.Fatalf("follower ServerCatalog failed after first caller canceled: %v", callErr)
	}
}

func TestPackerCatalogSingleflightDeduplicatesConcurrentColdStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock POSIX script test runs on unix")
	}

	tmp := t.TempDir()
	counter := filepath.Join(tmp, "calls.txt")
	want := []PackerCategory{
		{Name: "JSP", Children: []string{"ClassLoaderJSP"}},
		{Name: "Base64", Children: []string{"DefaultBase64", "GzipBase64"}},
	}
	payload := packerCatalogJSON(want)
	script := strings.Join([]string{
		"printf 'x' >> \"" + counter + "\"",
		"sleep 0.05",
		"printf '%s\\n' '" + payload + "'",
	}, "\n")
	setupMockJavagenDir(t, script)

	runner := NewRunner()
	const callers = 10
	results := make([][]PackerCategory, callers)
	errs := make([]error, callers)

	startGate := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := range callers {
		go func(idx int) {
			defer wg.Done()
			<-startGate
			results[idx], errs[idx] = runner.PackerCatalog(t.Context())
		}(i)
	}
	close(startGate)
	wg.Wait()

	for i := range callers {
		if errs[i] != nil {
			t.Fatalf("caller %d failed: %v", i, errs[i])
		}
		if !reflect.DeepEqual(results[i], want) {
			t.Fatalf("caller %d got %+v, want %+v", i, results[i], want)
		}
	}

	// Verify returned slices are independent clones.
	results[0][0].Name = "Mutated"
	results[0][0].Children[0] = "MutatedChild"
	for i := 1; i < callers; i++ {
		if results[i][0].Name != "JSP" || results[i][0].Children[0] != "ClassLoaderJSP" {
			t.Fatalf("caller %d observed mutation from caller 0: %+v", i, results[i])
		}
	}

	calls, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if string(calls) != "x" {
		t.Fatalf("expected exactly 1 javagen-cli subprocess execution, got %d (%q)", len(calls), string(calls))
	}
}

func TestServerCatalogSingleflightDeduplicatesConcurrentColdStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock POSIX script test runs on unix")
	}

	tmp := t.TempDir()
	counter := filepath.Join(tmp, "calls.txt")
	want := []ServerCatalogEntry{
		{Name: "Tomcat", MinimumTargetJREVersion: 50, ShellTypes: []string{"Filter", "Valve"}, Suo5ShellTypes: []string{"Filter"}},
	}
	payload := serverCatalogJSON(want)
	script := strings.Join([]string{
		"printf 'x' >> \"" + counter + "\"",
		"sleep 0.05",
		"printf '%s\\n' '" + payload + "'",
	}, "\n")
	setupMockJavagenDir(t, script)

	runner := NewRunner()
	const callers = 10
	results := make([][]ServerCatalogEntry, callers)
	errs := make([]error, callers)

	startGate := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := range callers {
		go func(idx int) {
			defer wg.Done()
			<-startGate
			results[idx], errs[idx] = runner.ServerCatalog(t.Context())
		}(i)
	}
	close(startGate)
	wg.Wait()

	for i := range callers {
		if errs[i] != nil {
			t.Fatalf("caller %d failed: %v", i, errs[i])
		}
		if !reflect.DeepEqual(results[i], want) {
			t.Fatalf("caller %d got %+v, want %+v", i, results[i], want)
		}
	}

	results[0][0].ShellTypes[0] = "Mutated"
	for i := 1; i < callers; i++ {
		if results[i][0].ShellTypes[0] != "Filter" {
			t.Fatalf("caller %d observed mutation from caller 0: %+v", i, results[i])
		}
	}

	calls, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if string(calls) != "x" {
		t.Fatalf("expected exactly 1 javagen-cli subprocess execution, got %d (%q)", len(calls), string(calls))
	}
}

func startSlowCatalogLoader(b *testing.B, runner *Runner, readyFile string) func() {
	b.Helper()
	ctx := b.Context()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_, _ = runner.PackerCatalog(ctx)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_, _ = runner.ServerCatalog(ctx)
			}
		}
	}()
	waitForFile(b, readyFile, 5*time.Second)
	return func() {
		close(stop)
		wg.Wait()
	}
}

func BenchmarkCatalogInvalidateWhileLoading(b *testing.B) {
	readyFile := filepath.Join(b.TempDir(), "ready")
	script := strings.Join([]string{
		": > \"" + readyFile + "\"",
		"sleep 0.05",
		"exit 1",
	}, "\n")
	setupMockJavagenDirTB(b, script)

	runner := NewRunner()
	stopLoader := startSlowCatalogLoader(b, runner, readyFile)
	defer stopLoader()

	b.ResetTimer()
	for b.Loop() {
		runner.InvalidateCatalogCache()
	}
	b.StopTimer()
}

func BenchmarkCatalogCanceledCallerWhileLoading(b *testing.B) {
	readyFile := filepath.Join(b.TempDir(), "ready")
	script := strings.Join([]string{
		": > \"" + readyFile + "\"",
		"sleep 0.05",
		"exit 1",
	}, "\n")
	setupMockJavagenDirTB(b, script)

	runner := NewRunner()
	stopLoader := startSlowCatalogLoader(b, runner, readyFile)
	defer stopLoader()

	canceledCtx, cancel := context.WithCancel(b.Context())
	cancel()

	b.ResetTimer()
	for b.Loop() {
		_, _ = runner.PackerCatalog(canceledCtx)
		_, _ = runner.ServerCatalog(canceledCtx)
	}
	b.StopTimer()
}
