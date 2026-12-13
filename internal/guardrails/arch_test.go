package guardrails

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"noone/internal/scriptgen"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	dir := wd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not locate go.mod from %s", wd)
		}
		dir = parent
	}
}

func TestNoCGOImports(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	for _, sub := range []string{"cmd", "internal", "tests"} {
		err := filepath.WalkDir(filepath.Join(root, sub), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				t.Errorf("parse %s: %v", path, err)
				return nil
			}
			for _, imp := range f.Imports {
				if imp.Path.Value == `"C"` {
					t.Errorf("CGO import \"C\" forbidden (keep CGO_ENABLED=0): %s", path)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", sub, err)
		}
	}
}

func TestNoThirdPartyHTTPRouter(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	content := string(raw)
	for _, forbidden := range []string{
		"github.com/gin-gonic/gin",
		"github.com/labstack/echo",
		"github.com/go-chi/chi",
		"github.com/gorilla/mux",
		"github.com/gofiber/fiber",
	} {
		if strings.Contains(content, forbidden) {
			t.Errorf("go.mod must not add third-party HTTP router %q (use stdlib net/http)", forbidden)
		}
	}
}

func TestFrontendFetchCentralizedInAPITS(t *testing.T) {
	root := repoRoot(t)
	srcDir := filepath.Join(root, "frontend", "src")
	allowed := filepath.Clean(filepath.Join(srcDir, "api.ts"))
	reFetch := regexp.MustCompile(`\b(?:window\.)?fetch\s*\(`)
	reXHR := regexp.MustCompile(`\bnew\s+XMLHttpRequest\b`)

	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || (!strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx")) {
			return nil
		}
		if filepath.Clean(path) == allowed {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text := string(raw)
		if reFetch.MatchString(text) || reXHR.MatchString(text) {
			rel, _ := filepath.Rel(root, path)
			t.Errorf("%s calls fetch/XMLHttpRequest directly; route all API calls through frontend/src/api.ts", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk frontend/src: %v", err)
	}
}

func stripJavaCommentsAndStrings(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	i := 0
	for i < len(src) {
		c := src[i]
		if c == '/' && i+1 < len(src) && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i += 2
			continue
		}
		if c == '"' || c == '\'' {
			quote := c
			b.WriteByte(' ')
			i++
			for i < len(src) {
				if src[i] == '\\' && i+1 < len(src) {
					i += 2
					continue
				}
				if src[i] == quote {
					i++
					break
				}
				i++
			}
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func TestJavaSingleClassAndBytecodeVersions(t *testing.T) {
	root := repoRoot(t)

	// 1. No synthetic/inner *$*.class files anywhere in embedded dist.
	distDir := filepath.Join(root, "internal", "assets", "dist")
	if err := filepath.WalkDir(distDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".class") && strings.Contains(d.Name(), "$") {
			t.Errorf("inner/anonymous Java class file forbidden in dist: %s", path)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk dist: %v", err)
	}

	// 2. Verify classfile magic + exact bytecode version for each single .class artifact.
	//    Connector and ALL Java plugins MUST target Java 1.5 (49.0) so Java 5+ JVMs can load them.
	expectedVersions := []struct {
		rel   string
		major uint16
		minor uint16
	}{
		{"internal/assets/dist/NoOneConnector.class", 49, 0},
		{"internal/assets/dist/plugins/DiagSysInfoPlugin.class", 49, 0},
		{"internal/assets/dist/plugins/FsManagerPlugin.class", 49, 0},
		{"internal/assets/dist/plugins/CmdExecPlugin.class", 49, 0},
	}
	for _, tc := range expectedVersions {
		data, err := os.ReadFile(filepath.Join(root, tc.rel))
		if err != nil {
			t.Fatalf("read %s: %v", tc.rel, err)
		}
		if len(data) < 8 || binary.BigEndian.Uint32(data[0:4]) != 0xCAFEBABE {
			t.Fatalf("%s is not a valid Java classfile", tc.rel)
		}
		minor := binary.BigEndian.Uint16(data[4:6])
		major := binary.BigEndian.Uint16(data[6:8])
		if major != tc.major || minor != tc.minor {
			t.Errorf("%s bytecode version = %d.%d, want %d.%d", tc.rel, major, minor, tc.major, tc.minor)
		}
	}

	// 2b. Universal plugin bytecode ceiling: EVERY embedded Java plugin .class must be <= 49.0 (Java 1.5+).
	pluginsDistDir := filepath.Join(distDir, "plugins")
	if err := filepath.WalkDir(pluginsDistDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".class") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if len(data) < 8 || binary.BigEndian.Uint32(data[0:4]) != 0xCAFEBABE {
			t.Errorf("%s is not a valid Java classfile", path)
			return nil
		}
		major := binary.BigEndian.Uint16(data[6:8])
		if major > 49 {
			t.Errorf("%s bytecode major = %d, exceeds Java 1.5 ceiling (49); compile with -source 1.5 -target 1.5", path, major)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk %s: %v", pluginsDistDir, err)
	}

	// 3. Static source guard: no inner classes, anonymous classes, lambdas, or post-Java-1.5 compile-time APIs in Java target sources.
	reClassDecl := regexp.MustCompile(`\bclass\s+[A-Za-z_][A-Za-z0-9_]*`)
	reAnonClass := regexp.MustCompile(`\bnew\s+[A-Za-z_][A-Za-z0-9_$.<>]*\s*\([^;{}]*\)\s*\{`)
	javaSources := []string{"connectors/java/NoOneConnector.java"}
	if err := filepath.WalkDir(filepath.Join(root, "plugins"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "bin" || d.Name() == "obj" || d.Name() == "out" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".java") {
			rel, _ := filepath.Rel(root, path)
			javaSources = append(javaSources, filepath.ToSlash(rel))
		}
		return nil
	}); err != nil {
		t.Fatalf("walk plugins java sources: %v", err)
	}
	forbiddenJava15APIs := []string{
		"import java.nio.file.",
		"import java.util.Base64",
		"import java.time.",
		"import java.util.Optional",
		"import java.util.stream.",
		".isAlive(",
		".destroyForcibly(",
		"StandardCharsets.",
	}
	for _, rel := range javaSources {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		clean := stripJavaCommentsAndStrings(string(raw))
		if strings.Contains(clean, "->") {
			t.Errorf("%s contains Java lambda (->), which emits synthetic/inner classes", rel)
		}
		if matches := reClassDecl.FindAllString(clean, -1); len(matches) != 1 {
			t.Errorf("%s declares %d classes (%v); must declare exactly 1 top-level class", rel, len(matches), matches)
		}
		if m := reAnonClass.FindString(clean); m != "" {
			t.Errorf("%s appears to declare an anonymous class (%q), which produces $1.class", rel, m)
		}
		for _, api := range forbiddenJava15APIs {
			if strings.Contains(clean, api) {
				t.Errorf("%s uses post-Java-1.5 compile-time API %q; use Java 1.5 APIs or dynamic reflection", rel, api)
			}
		}
	}
}

func TestDistSourceParityAndZeroExternalNodeDeps(t *testing.T) {
	root := repoRoot(t)

	// Text-copied connector/plugin sources must match internal/assets/dist/ (run ./scripts/build-assets.sh after edits).
	pairs := [][2]string{
		{"connectors/dotnet/NoOneConnector.ashx", "internal/assets/dist/NoOneConnector.ashx"},
		{"connectors/php/NoOneConnector.php", "internal/assets/dist/NoOneConnector.php"},
		{"connectors/node/NoOneConnector.js", "internal/assets/dist/NoOneConnector.js"},
		{"plugins/diag_sys_info/php/diag_sys_info.php", "internal/assets/dist/plugins/diag_sys_info.php"},
		{"plugins/diag_sys_info/node/diag_sys_info.js", "internal/assets/dist/plugins/diag_sys_info.js"},
		{"plugins/diag_sys_info/asp/diag_sys_info.asp.js", "internal/assets/dist/plugins/diag_sys_info.asp.js"},
		{"plugins/fs_manager/php/fs_manager.php", "internal/assets/dist/plugins/fs_manager.php"},
		{"plugins/fs_manager/node/fs_manager.js", "internal/assets/dist/plugins/fs_manager.js"},
		{"plugins/cmd_exec/php/cmd_exec.php", "internal/assets/dist/plugins/cmd_exec.php"},
		{"plugins/cmd_exec/node/cmd_exec.js", "internal/assets/dist/plugins/cmd_exec.js"},
	}
	for _, p := range pairs {
		src, err := os.ReadFile(filepath.Join(root, p[0]))
		if err != nil {
			t.Fatalf("read %s: %v", p[0], err)
		}
		dst, err := os.ReadFile(filepath.Join(root, p[1]))
		if err != nil {
			t.Fatalf("read %s: %v", p[1], err)
		}
		if !bytes.Equal(src, dst) {
			t.Errorf("%s differs from %s; run ./scripts/build-assets.sh to sync embedded dist artifacts", p[0], p[1])
		}
	}

	// Node.js connector & plugins must only require built-in Node modules (zero npm deps).
	allowedBuiltins := map[string]bool{
		"crypto": true, "vm": true, "os": true, "v8": true, "path": true,
		"util": true, "zlib": true, "perf_hooks": true, "url": true,
		"querystring": true, "fs": true, "http": true, "https": true,
		"child_process": true,
	}
	reRequire := regexp.MustCompile(`require\s*\(\s*['"]([^'"]+)['"]\s*\)`)
	for _, rel := range []string{
		"connectors/node/NoOneConnector.js",
		"plugins/diag_sys_info/node/diag_sys_info.js",
		"plugins/fs_manager/node/fs_manager.js",
		"plugins/cmd_exec/node/cmd_exec.js",
	} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		for _, m := range reRequire.FindAllStringSubmatch(string(raw), -1) {
			mod := strings.TrimPrefix(m[1], "node:")
			if !allowedBuiltins[mod] {
				t.Errorf("%s requires non-builtin module %q (connectors/plugins must have zero external dependencies)", rel, m[1])
			}
		}
	}
}

func TestSeedSandboxClearsInPlace(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "scripts", "seed-sandbox.sh"))
	if err != nil {
		t.Fatalf("read scripts/seed-sandbox.sh: %v", err)
	}
	text := string(raw)
	if strings.Contains(text, `rm -rf "$SB"`) || strings.Contains(text, `rm -rf "$RO"`) {
		t.Fatalf("scripts/seed-sandbox.sh must clear bind-mounted directories in place (preserving Docker bind-mount inode)")
	}
	if !strings.Contains(text, `-mindepth 1`) {
		t.Fatalf("scripts/seed-sandbox.sh expected to clear contents in place with find -mindepth 1")
	}
}

func TestCompiledAndScriptAssetsMatchSourceManifest(t *testing.T) {
	root := repoRoot(t)
	manifestPath := filepath.Join(root, "internal", "assets", "dist", "sources.sha256")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read %s: %v (run ./scripts/build-assets.sh)", manifestPath, err)
	}
	recorded := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		recorded[fields[1]] = fields[0]
	}

	exts := map[string]bool{
		".java": true, ".cs": true, ".csproj": true, ".ashx": true,
		".php": true, ".js": true, ".asp": true,
	}
	var current []string
	for _, sub := range []string{"connectors", "plugins"} {
		err := filepath.WalkDir(filepath.Join(root, sub), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "bin" || d.Name() == "obj" {
					return filepath.SkipDir
				}
				return nil
			}
			if !exts[filepath.Ext(d.Name())] {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			current = append(current, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", sub, err)
		}
	}
	sort.Strings(current)

	if len(current) != len(recorded) {
		t.Fatalf("connector/plugin source count = %d, manifest has %d entries; run ./scripts/build-assets.sh", len(current), len(recorded))
	}
	for _, rel := range current {
		want, ok := recorded[rel]
		if !ok {
			t.Errorf("source %s missing from internal/assets/dist/sources.sha256; run ./scripts/build-assets.sh", rel)
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if got != want {
			t.Errorf("source %s changed since last asset build (got %s, manifest %s); run ./scripts/build-assets.sh", rel, got[:12], want[:12])
		}
	}
}

func TestGitignoreDoesNotIgnoreEmbeddedDist(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "dist/" {
			t.Fatalf(".gitignore contains bare 'dist/' which ignores embedded internal/assets/dist/; use '/dist/' instead")
		}
	}
}

func TestSQLiteOnlyThroughSQLiteDB(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	allowedDir := filepath.Clean(filepath.Join(root, "internal", "sqlitedb"))

	for _, sub := range []string{"cmd", "internal", "tests"} {
		err := filepath.WalkDir(filepath.Join(root, sub), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			if filepath.Dir(filepath.Clean(path)) == allowedDir {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				t.Errorf("parse %s: %v", path, err)
				return nil
			}
			for _, imp := range f.Imports {
				pkg := strings.Trim(imp.Path.Value, `"`)
				if pkg == "modernc.org/sqlite" || pkg == "modernc.org/sqlite/lib" || pkg == "modernc.org/libc" {
					rel, _ := filepath.Rel(root, path)
					t.Errorf("%s imports %q directly; route all SQLite access through noone/internal/sqlitedb so modernc libc environment sanitization always runs", rel, pkg)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", sub, err)
		}
	}
}

func TestNoGUIBinaryDecoupledFromMyGo(t *testing.T) {
	root := repoRoot(t)
	targets := []struct {
		goos string
		tags string
	}{
		{"darwin", "nogui"},
		{"linux", "nogui"},
		{"linux", ""},
		{"windows", "nogui"},
	}
	for _, tc := range targets {
		args := []string{"list", "-deps"}
		if tc.tags != "" {
			args = append(args, "-tags", tc.tags)
		}
		args = append(args, "./cmd/noone-desktop")

		cmd := exec.Command("go", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+tc.goos, "GOARCH=amd64")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v (GOOS=%s): %v\n%s", args, tc.goos, err, string(out))
		}
		deps := "\n" + string(out)
		for _, forbidden := range []string{"github.com/egoist/mygo", "github.com/ebitengine/purego"} {
			if strings.Contains(deps, "\n"+forbidden+"\n") || strings.Contains(deps, "\n"+forbidden+"/") {
				t.Errorf("GOOS=%s tags=%q links forbidden desktop dependency %q", tc.goos, tc.tags, forbidden)
			}
		}
	}
}

// TestNothingKeepsEveryMethod verifies that building cmd/noone-desktop does not
// reach reflect.Value.Method or MethodByName with an unknown name (<ReflectMethod>),
// which disables Go linker dead-code elimination and inflates binary size.
func TestNothingKeepsEveryMethod(t *testing.T) {
	if testing.Short() {
		t.Skip("links the full binary")
	}
	root := repoRoot(t)
	cases := []struct {
		name string
		tags string
		goos string
	}{
		{name: "nogui_linux", tags: "nogui", goos: "linux"},
		{name: "default_host", tags: "", goos: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outBin := filepath.Join(t.TempDir(), "noone-desktop")
			args := []string{"build"}
			if tc.tags != "" {
				args = append(args, "-tags", tc.tags)
			}
			args = append(args, "-ldflags=-dumpdep", "-o", outBin, "./cmd/noone-desktop")
			cmd := exec.Command("go", args...)
			cmd.Dir = root
			env := append(os.Environ(), "CGO_ENABLED=0")
			if tc.goos != "" {
				env = append(env, "GOOS="+tc.goos, "GOARCH=amd64")
			}
			cmd.Env = env
			stderr, err := cmd.StderrPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			var other []string
			sc := bufio.NewScanner(stderr)
			sc.Buffer(make([]byte, 1<<20), 1<<20)
			for sc.Scan() {
				line := sc.Text()
				from, _, ok := strings.Cut(line, " -> ")
				if !ok {
					if len(other) < 20 {
						other = append(other, line)
					}
					continue
				}
				if name, ok := strings.CutSuffix(from, " <ReflectMethod>"); ok {
					seen[name] = true
				}
			}
			if err := cmd.Wait(); err != nil {
				t.Fatalf("go build (%s): %v\n%s", tc.name, err, strings.Join(other, "\n"))
			}
			if len(seen) > 0 {
				var names []string
				for n := range seen {
					names = append(names, n)
				}
				sort.Strings(names)
				t.Errorf("reachable <ReflectMethod> symbols keep every exported method in %s:\n%s", tc.name, strings.Join(names, "\n"))
			}
		})
	}
}

func TestFakeUserAgentTemplatesParity(t *testing.T) {
	root := repoRoot(t)
	tsPath := filepath.Join(root, "frontend", "src", "lib", "javaTrafficGate.ts")
	raw, err := os.ReadFile(tsPath)
	if err != nil {
		t.Fatalf("read %s: %v", tsPath, err)
	}
	rePair := regexp.MustCompile(`withToken:\s*'([^']+)'\s*,\s*plain:\s*'([^']+)'`)
	matches := rePair.FindAllStringSubmatch(string(raw), -1)
	goTemplates := scriptgen.FakeUserAgentTemplates()
	if len(matches) != len(goTemplates) {
		t.Fatalf("frontend FAKE_USER_AGENT_TEMPLATES has %d entries, Go fakeUserAgentTemplates has %d", len(matches), len(goTemplates))
	}
	for i, tpl := range goTemplates {
		if matches[i][1] != tpl.WithToken || matches[i][2] != tpl.Plain {
			t.Errorf("fake UA template[%d] mismatch:\n  ts: withToken=%q plain=%q\n  go: withToken=%q plain=%q",
				i, matches[i][1], matches[i][2], tpl.WithToken, tpl.Plain)
		}
	}
}
