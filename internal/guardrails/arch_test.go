package guardrails

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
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

	"noone/internal/assets"
	"noone/internal/builder"
	"noone/internal/comm/traffic"
	"noone/internal/javaclass"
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

func TestCommLayerDoesNotImportBuilderOrScriptgen(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	commDir := filepath.Join(root, "internal", "comm")
	err := filepath.WalkDir(commDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			t.Errorf("parse %s: %v", path, parseErr)
			return nil
		}
		for _, imp := range f.Imports {
			unquoted := strings.Trim(imp.Path.Value, `"`)
			if unquoted == "noone/internal/builder" || strings.HasPrefix(unquoted, "noone/internal/builder/") ||
				unquoted == "noone/internal/scriptgen" || strings.HasPrefix(unquoted, "noone/internal/scriptgen/") {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s imports %q; internal/comm must not depend on builder/scriptgen", rel, unquoted)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal/comm: %v", err)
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
			for i+1 < len(src) && (src[i] != '*' || src[i+1] != '/') {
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

	// 2. Verify classfile magic + exact bytecode version for each core/mux/bridge single .class artifact.
	expectedCoreVersions := []struct {
		rel   string
		major uint16
		minor uint16
	}{
		{"internal/assets/dist/NoOneConnector.class", 49, 0},
		{"internal/assets/dist/NoOneConnector_j8.class", 52, 0},
		{"internal/assets/dist/mux/NoOneMuxEngine.class", 49, 0},
		{"internal/assets/dist/mux/NoOneMuxEngine_j8.class", 52, 0},
		{"internal/assets/dist/mux/ServletStreamBridge.class", 50, 0},
		{"internal/assets/dist/mux/ServletStreamBridge_j8.class", 52, 0},
		{"internal/assets/dist/mux/JakartaServletStreamBridge.class", 52, 0},
		{"internal/assets/dist/mux/WebFluxStreamBridge.class", 52, 0},
		{"internal/assets/dist/mux/NettyStreamBridge.class", 52, 0},
		{"internal/assets/dist/codeexec/JavaCodeExecHostPlugin.class", 49, 0},
		{"internal/assets/dist/codeexec/JavaCodeExecRunnerPlugin.class", 49, 0},
		{"internal/assets/dist/codeexec/JavaCodeExecJarHostPlugin.class", 49, 0},
		{"internal/assets/dist/codeexec/JavaCodeExecJnaAdapterPlugin.class", 49, 0},
		{"internal/assets/dist/codeexec/JavaCodeExecNativeHelperPlugin.class", 49, 0},
	}
	for _, tc := range expectedCoreVersions {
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

	// 2b. Per-variant Java plugin bytecode & class randomization check:
	//     Baseline variants must be 49.0 (Java 1.5), JDK 8 variants 52.0, JDK 11 variants 55.0.
	javaVariantSpecs := make(map[string]assets.PluginVariantSpec)
	javaSourceSpecs := make(map[string]assets.PluginVariantSpec)
	for _, spec := range assets.AllPluginVariants() {
		if spec.Runtime != "java" {
			continue
		}
		relDist := filepath.ToSlash(filepath.Join("internal", "assets", filepath.FromSlash(spec.DistPath)))
		javaVariantSpecs[relDist] = spec
		javaSourceSpecs[spec.SourcePath] = spec

		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relDist)))
		if err != nil {
			t.Fatalf("read %s: %v", relDist, err)
		}
		if len(data) < 8 || binary.BigEndian.Uint32(data[0:4]) != 0xCAFEBABE {
			t.Fatalf("%s is not a valid Java classfile", relDist)
		}
		minor := binary.BigEndian.Uint16(data[4:6])
		major := binary.BigEndian.Uint16(data[6:8])
		if major != spec.BytecodeMajor || minor != 0 {
			t.Errorf("%s (%s) bytecode version = %d.%d, want %d.0", relDist, spec.VariantID, major, minor, spec.BytecodeMajor)
		}
		if spec.BytecodeMajor <= 49 {
			for _, sym := range []string{"javax/net/ssl/SSLParameters", "javax/net/ssl/SNIHostName"} {
				if bytes.Contains(data, []byte(sym)) {
					t.Errorf("%s (%s) targets Java 1.5 and constant pool references post-Java-1.5 class %q", relDist, spec.VariantID, sym)
				}
			}
		}
		renamed, fqcn, err := javaclass.RandomizeClassName(data, "Plugin")
		if err != nil || len(renamed) == 0 || !strings.HasSuffix(fqcn, "Plugin") {
			t.Errorf("%s (%s) failed RandomizeClassName: %v", relDist, spec.VariantID, err)
		}
	}

	pluginsDistDir := filepath.Join(distDir, "plugins")
	if err := filepath.WalkDir(pluginsDistDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".class") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if _, ok := javaVariantSpecs[rel]; !ok {
			t.Errorf("unregistered Java plugin classfile in dist: %s", rel)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk %s: %v", pluginsDistDir, err)
	}

	// 3. Static source guard: every Java target source must declare 1 top-level class with no anonymous inner classes or lambdas;
	//    Java 1.5 target sources (core, mux, and baseline plugins) must also avoid post-Java-1.5 compile-time APIs.
	reClassDecl := regexp.MustCompile(`\bclass\s+[A-Za-z_][A-Za-z0-9_]*`)
	reNewHead := regexp.MustCompile(`\bnew\s+[A-Za-z_][A-Za-z0-9_$.<>]*\s*\(`)
	findAnonymousClass := func(src string) string {
		for _, loc := range reNewHead.FindAllStringIndex(src, -1) {
			openIdx := loc[1] - 1
			depth := 0
			closeIdx := -1
			for i := openIdx; i < len(src); i++ {
				switch src[i] {
				case '(':
					depth++
				case ')':
					depth--
					if depth == 0 {
						closeIdx = i
					}
				}
				if closeIdx >= 0 {
					break
				}
			}
			if closeIdx < 0 {
				continue
			}
			j := closeIdx + 1
			for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
				j++
			}
			if j < len(src) && src[j] == '{' {
				return src[loc[0] : j+1]
			}
		}
		return ""
	}
	javaSources := []string{"connectors/java/NoOneConnector.java", "connectors/java/mux/NoOneMuxEngine.java"}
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
		"import javax.net.ssl.SSLParameters",
		"import javax.net.ssl.SNIHostName",
		"Arrays.copyOf",
	}
	for _, rel := range javaSources {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		clean := stripJavaCommentsAndStrings(string(raw))
		if matches := reClassDecl.FindAllString(clean, -1); len(matches) != 1 {
			t.Errorf("%s declares %d classes (%v); must declare exactly 1 top-level class", rel, len(matches), matches)
		}
		if m := findAnonymousClass(clean); m != "" {
			t.Errorf("%s appears to declare an anonymous class (%q), which produces $1.class", rel, m)
		}
		if strings.Contains(clean, "->") {
			t.Errorf("%s must not contain Java lambda (->)", rel)
		}
		spec, isPlugin := javaSourceSpecs[rel]
		isJava15Target := (!isPlugin && !strings.HasSuffix(rel, "_j8.java")) || (isPlugin && spec.BytecodeMajor <= 49)
		if isJava15Target {
			for _, api := range forbiddenJava15APIs {
				if strings.Contains(clean, api) {
					t.Errorf("%s targets Java 1.5 and uses post-Java-1.5 compile-time API %q", rel, api)
				}
			}
		}
	}
}

func TestLightweightDefaultConnectorsAndAdapters(t *testing.T) {
	root := repoRoot(t)
	for _, tc := range []struct {
		rel string
		max int64
	}{
		{"internal/assets/dist/NoOneConnector.class", 28672},
		{"internal/assets/dist/NoOneConnector_j8.class", 28672},
		{"internal/assets/dist/NoOneConnector.dll", 36864},
		{"internal/assets/dist/NoOneConnector_net8.dll", 36864},
		{"internal/assets/dist/NoOneConnector.js", 32768},
	} {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(tc.rel)))
		if err != nil {
			t.Fatalf("stat %s: %v", tc.rel, err)
		}
		if info.Size() > tc.max {
			t.Errorf("%s size = %d, exceeds lightweight limit %d", tc.rel, info.Size(), tc.max)
		}
	}

	forbiddenAdapters := []string{
		"java/lang/reflect/InvocationHandler", "java.lang.reflect.InvocationHandler",
		"X-NNEP-Upgrade", "X-NNEP-Duplex", "application/grpc+nnep",
		"io/netty/handler/codec/http/websocketx/", "HandshakeWebSocketService",
	}
	adapterRoot := filepath.Join(root, "javagen-cli")
	for _, tc := range []struct {
		name  string
		major uint16
	}{
		{"NoOneAdapterBase", 50},
		{"NoOneWebFluxAdapterBase", 52},
		{"NoOneNettyAdapterBase", 52},
	} {
		sourcePath := filepath.Join(adapterRoot, "src", "main", "java", "com", "noone", "javagen", "adapter", tc.name+".java")
		raw, err := os.ReadFile(sourcePath)
		if err != nil {
			t.Fatalf("read %s: %v", sourcePath, err)
		}
		for _, forbidden := range forbiddenAdapters {
			if strings.Contains(string(raw), forbidden) {
				t.Errorf("%s source contains stream host symbol %q", tc.name, forbidden)
			}
		}
		compiledPath := filepath.Join(adapterRoot, "build", "classes", "java", "main", "com", "noone", "javagen", "adapter", tc.name+".class")
		compiled, err := os.ReadFile(compiledPath)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(compiled) < 8 || binary.BigEndian.Uint16(compiled[6:8]) > tc.major {
			t.Errorf("%s has invalid bytecode version; run just test-javagen", tc.name)
		}
		for _, forbidden := range forbiddenAdapters {
			if bytes.Contains(compiled, []byte(forbidden)) {
				t.Errorf("%s constant pool contains stream host symbol %q", tc.name, forbidden)
			}
		}
	}

	for _, name := range []string{"ServletStreamBridge.class", "ServletStreamBridge_j8.class", "JakartaServletStreamBridge.class"} {
		raw, err := os.ReadFile(filepath.Join(root, "internal", "assets", "dist", "mux", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"reactor/", "org/springframework/web/server/", "io/netty/"} {
			if bytes.Contains(raw, []byte(forbidden)) {
				t.Errorf("%s constant pool references %q", name, forbidden)
			}
		}
	}

	generator := builder.NewGenerator()
	for _, tc := range []struct {
		runtime string
		profile string
	}{
		{"java", "jsp"},
		{"java", "jspx"},
		{"dotnet", "aspnet-core"},
		{"dotnet", "iis-ashx"},
		{"dotnet", "iis-aspx"},
		{"nodejs", "cjs"},
	} {
		result, err := generator.Build(builder.BuildRequest{
			Runtime: tc.runtime, Profile: tc.profile,
			PSKHex: strings.Repeat("01", 32), SiteBaseID: [12]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12},
		})
		if err != nil {
			t.Fatalf("build default %s/%s: %v", tc.runtime, tc.profile, err)
		}
		for _, forbidden := range []string{"X-NNEP-Upgrade", "X-NNEP-Duplex", "application/grpc+nnep"} {
			if strings.Contains(result.Content, forbidden) {
				t.Errorf("default %s/%s contains stream handshake feature %q", tc.runtime, tc.profile, forbidden)
			}
		}
	}
}

func TestBootstrapStubContainsNoConnectorCoreAndFitsBudget(t *testing.T) {
	generator := builder.NewGenerator()
	for _, target := range []struct {
		runtime   string
		profiles  []string
		max       int
		forbidden []string
	}{
		{"java", []string{"jsp", "jspx"}, 24576, []string{"NN_CONNECTOR_B64", "NN_CONNECTOR_CLASS", "nnepEncodeMap", "pluginLoad"}},
		{"dotnet", []string{"aspnet-core", "iis-ashx", "iis-aspx"}, 24576, []string{"ConnectorB64", "DecodeNTLV", "ReplayCache"}},
		{"nodejs", []string{"cjs", "esm"}, 14336, []string{"EmbeddedConnector", "encodeNTLV", "ReplayCache", "pluginLoad"}},
		{"php", []string{"standalone", "prepend"}, 18432, []string{"class NoOneConnector", "nnepEncodeMap", "ReplayCache"}},
		{"asp", []string{"standalone"}, 24576, []string{"NoOneConnector.prototype._dispatch", "nnepEncodeMap", "ReplayCache"}},
	} {
		for _, profile := range target.profiles {
			t.Run(target.runtime+"/"+profile, func(t *testing.T) {
				result, err := generator.Build(builder.BuildRequest{Runtime: target.runtime, Profile: profile, PSKHex: strings.Repeat("01", 32)})
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Content) > target.max {
					t.Errorf("bootstrap stub size = %d, limit = %d", len(result.Content), target.max)
				}
				for _, symbol := range target.forbidden {
					if strings.Contains(result.Content, symbol) {
						t.Errorf("bootstrap stub contains connector core symbol %q", symbol)
					}
				}
			})
		}
	}
	t.Run("dotnet/iis-asmx", func(t *testing.T) {
		var soapProfile traffic.TrafficProfile
		for _, profile := range traffic.BuiltinTrafficProfiles() {
			if profile.ID == "nnep-soap-v1" {
				soapProfile = profile
				break
			}
		}
		if soapProfile.ID == "" {
			t.Fatal("nnep-soap-v1 not found")
		}
		result, err := generator.Build(builder.BuildRequest{
			Runtime: "dotnet", Profile: "iis-asmx", PSKHex: strings.Repeat("01", 32), TrafficProfile: &soapProfile,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Content) > 24576 {
			t.Errorf("ASMX bootstrap stub size = %d, limit = 24576", len(result.Content))
		}
		for _, symbol := range []string{"ConnectorB64", "DecodeNTLV", "ReplayCache"} {
			if strings.Contains(result.Content, symbol) {
				t.Errorf("ASMX bootstrap stub contains connector core symbol %q", symbol)
			}
		}
		for _, feature := range []string{"X-NNEP-Upgrade", "X-NNEP-Duplex", "application/grpc+nnep", "HostHook", "HandleDuplex"} {
			if strings.Contains(result.Content, feature) {
				t.Errorf("ASMX stub contains stream feature %q", feature)
			}
		}
	})
	for _, name := range []string{"NoOneAdapterBase", "NoOneWebFluxAdapterBase", "NoOneNettyAdapterBase"} {
		for _, extension := range []string{".java", ".class"} {
			path := filepath.Join(repoRoot(t), "javagen-cli")
			if extension == ".java" {
				path = filepath.Join(path, "src", "main", "java", "com", "noone", "javagen", "adapter", name+extension)
			} else {
				path = filepath.Join(path, "build", "classes", "java", "main", "com", "noone", "javagen", "adapter", name+extension)
			}
			raw, err := os.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) && extension == ".class" {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, symbol := range []string{"cfgConnectorChunks", "loadConnectorBytes", "cfgConnectorClassName"} {
				if bytes.Contains(raw, []byte(symbol)) {
					t.Errorf("%s%s retains embedded connector symbol %q", name, extension, symbol)
				}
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
		{"connectors/node/mux/node_mux_ext.js", "internal/assets/dist/mux/node_mux_ext.js"},
	}
	nodeSources := []string{
		"connectors/node/NoOneConnector.js",
		"connectors/node/mux/node_mux_ext.js",
	}
	registeredDistFiles := make(map[string]bool)
	for _, spec := range assets.AllPluginVariants() {
		relDist := filepath.ToSlash(filepath.Join("internal", "assets", filepath.FromSlash(spec.DistPath)))
		registeredDistFiles[relDist] = true
		if spec.Runtime == "php" || spec.Runtime == "nodejs" || spec.Runtime == "asp" {
			pairs = append(pairs, [2]string{spec.SourcePath, relDist})
		}
		if spec.Runtime == "nodejs" {
			nodeSources = append(nodeSources, spec.SourcePath)
		}
	}
	for _, p := range pairs {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p[0])))
		if err != nil {
			t.Fatalf("read %s: %v", p[0], err)
		}
		dst, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p[1])))
		if err != nil {
			t.Fatalf("read %s: %v", p[1], err)
		}
		if !bytes.Equal(src, dst) {
			t.Errorf("%s differs from %s; run ./scripts/build-assets.sh to sync embedded dist artifacts", p[0], p[1])
		}
	}

	pluginsDir := filepath.Join(root, "internal", "assets", "dist", "plugins")
	if err := filepath.WalkDir(pluginsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if !registeredDistFiles[rel] {
			t.Errorf("unregistered plugin artifact in dist/plugins: %s", rel)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk dist/plugins: %v", err)
	}

	// Node.js connector & plugins must only require built-in Node modules (zero npm deps).
	allowedBuiltins := map[string]bool{
		"crypto": true, "vm": true, "os": true, "v8": true, "path": true,
		"util": true, "zlib": true, "perf_hooks": true, "url": true,
		"querystring": true, "fs": true, "net": true, "tls": true, "http": true, "https": true,
		"child_process": true, "async_hooks": true, "dgram": true, "dns": true,
	}
	reRequire := regexp.MustCompile(`require\s*\(\s*['"]([^'"]+)['"]\s*\)`)
	for _, rel := range nodeSources {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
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

func TestJavaAdapterDualTrackIsolation(t *testing.T) {
	root := repoRoot(t)
	adapterRoot := filepath.Join(root, "javagen-cli", "src", "main", "java", "com", "noone", "javagen", "adapter")
	compiledDir := filepath.Join(root, "javagen-cli", "build", "classes", "java", "main", "com", "noone", "javagen", "adapter")
	compiledPath := filepath.Join(compiledDir, "NoOneAdapterBase.class")
	if compiled, err := os.ReadFile(compiledPath); err == nil {
		if len(compiled) < 8 {
			t.Fatalf("NoOneAdapterBase.class is truncated: got %d bytes, want at least 8", len(compiled))
		}
		if major := binary.BigEndian.Uint16(compiled[6:8]); major > 50 {
			t.Fatalf("NoOneAdapterBase.class major = %d, want <= 50; run just test-javagen after changing the source set", major)
		}
		for _, forbidden := range []string{"reactor/", "org/springframework/web/server/", "io/netty/"} {
			if bytes.Contains(compiled, []byte(forbidden)) {
				t.Errorf("NoOneAdapterBase.class constant pool references %q", forbidden)
			}
		}
		innerMatches, _ := filepath.Glob(filepath.Join(compiledDir, "NoOneAdapterBase$*.class"))
		if len(innerMatches) > 0 {
			t.Errorf("NoOneAdapterBase must not emit inner classes, found %v", innerMatches)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	base, err := os.ReadFile(filepath.Join(adapterRoot, "NoOneAdapterBase.java"))
	if err != nil {
		t.Fatal(err)
	}
	clean := stripJavaCommentsAndStrings(string(base))
	for _, dependency := range []string{"reactor.", "org.springframework.web.server.", "org.springframework.http.", "io.netty."} {
		if strings.Contains(clean, dependency) {
			t.Errorf("NoOneAdapterBase contains reactive dependency %q", dependency)
		}
	}
	for _, name := range []string{"NoOneWebFluxAdapterBase", "NoOneNettyAdapterBase"} {
		raw, err := os.ReadFile(filepath.Join(adapterRoot, name+".java"))
		if err != nil {
			t.Fatal(err)
		}
		declaration := regexp.MustCompile(`class\s+` + name + `\s+extends\s+([A-Za-z0-9_$.]+)`).FindStringSubmatch(stripJavaCommentsAndStrings(string(raw)))
		if len(declaration) != 2 || declaration[1] == "NoOneAdapterBase" {
			t.Errorf("%s must have an independent base class", name)
		}
	}
}

func checkPHP53Source(path, text string) error {
	shortArray := regexp.MustCompile(`(?:return|=|\(|,)\s*\[`)
	packedInteger := regexp.MustCompile(`(?i)(?:pack|unpack)\s*\(\s*['"][^'"]*[JQPE]`)
	if shortArray.MatchString(stripPHPLiterals(text)) {
		return fmt.Errorf("%s contains PHP 5.4 short array syntax", path)
	}
	if packedInteger.MatchString(text) {
		return fmt.Errorf("%s contains unsupported PHP binary integer format", path)
	}
	forbiddenFunctions := []string{
		"array_column", "array_key_first", "array_key_last", "hash_equals",
		"intdiv", "random_bytes", "random_int", "str_contains", "str_starts_with", "str_ends_with",
	}
	for _, function := range forbiddenFunctions {
		if regexp.MustCompile(`(?i)(?:function\s+|[^A-Za-z0-9_])` + function + `\s*\(`).MatchString(text) {
			return fmt.Errorf("%s uses post-PHP-5.3 function %s", path, function)
		}
	}
	return nil
}

func stripPHPLiterals(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); {
		if text[i] != '\'' && text[i] != '"' {
			out.WriteByte(text[i])
			i++
			continue
		}
		quote := text[i]
		i++
		for i < len(text) {
			if text[i] == '\\' {
				i += 2
				continue
			}
			if text[i] == quote {
				i++
				break
			}
			i++
		}
		out.WriteString(`""`)
	}
	return out.String()
}

func TestPHP53SyntaxCompatibility(t *testing.T) {
	root := repoRoot(t)
	php53Files := []string{filepath.Join(root, "connectors", "php", "NoOneConnector.php")}
	var phpModernFiles []string
	for _, spec := range assets.AllPluginVariants() {
		if spec.Runtime != "php" {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(spec.SourcePath))
		if spec.Baseline || spec.MinMajor < 8 {
			php53Files = append(php53Files, full)
		} else {
			phpModernFiles = append(phpModernFiles, full)
		}
	}
	for _, path := range php53Files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if err := checkPHP53Source(path, string(raw)); err != nil {
			t.Error(err)
		}
	}
	if phpBin, err := exec.LookPath("php"); err == nil {
		for _, path := range phpModernFiles {
			out, err := exec.Command(phpBin, "-l", path).CombinedOutput()
			if err != nil {
				t.Errorf("php -l %s failed: %v\n%s", path, err, string(out))
			}
		}
	} else if os.Getenv("NOONE_REQUIRE_PHP_LINT") == "1" {
		t.Fatalf("php binary is required when NOONE_REQUIRE_PHP_LINT=1 to verify %d PHP 8 plugin variants: %v", len(phpModernFiles), err)
	} else {
		t.Logf("php not found in PATH; skipping php -l for %d PHP 8 variants", len(phpModernFiles))
	}
	profile := traffic.DefaultTrafficProfile()
	for _, prof := range []string{"standalone", "prepend"} {
		generated, err := scriptgen.GenerateWithTrafficProfile("php", prof, strings.Repeat("01", 32), &profile)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkPHP53Source("generated php/"+prof, generated.Content); err != nil {
			t.Error(err)
		}
	}
	for _, text := range []string{`return [1];`, `$value = [];`, `call_user_func([$this, "run"]);`, `$value = array(1, [2]);`} {
		if err := checkPHP53Source("short-array.php", text); err == nil {
			t.Errorf("short array syntax not detected: %s", text)
		}
	}
	for _, text := range []string{`return "/[,]+/";`, `$value = "list, [one]";`, `$value = array("(" , "[");`} {
		if err := checkPHP53Source("array-string.php", text); err != nil {
			t.Errorf("string literal treated as short array: %v", err)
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
	for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		recorded[fields[1]] = fields[0]
	}

	exts := map[string]bool{
		".java": true, ".cs": true, ".csproj": true, ".ashx": true,
		".php": true, ".js": true, ".asp": true, ".py": true, ".sh": true,
		".c": true, ".h": true,
	}
	var current []string
	for _, sub := range []string{"connectors", "plugins", "native", filepath.Join("javagen-cli", "src", "main", "java", "com", "noone", "javagen", "bridge")} {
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
	if err := filepath.WalkDir(filepath.Join(root, "internal", "assets", "dist", "mux"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		current = append(current, filepath.ToSlash(rel))
		return nil
	}); err != nil {
		t.Fatalf("walk dist/mux: %v", err)
	}
	if err := filepath.WalkDir(filepath.Join(root, "internal", "assets", "dist", "priv"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		current = append(current, filepath.ToSlash(rel))
		return nil
	}); err != nil {
		t.Fatalf("walk dist/priv: %v", err)
	}
	if err := filepath.WalkDir(filepath.Join(root, "internal", "assets", "dist", "codeexec"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		current = append(current, filepath.ToSlash(rel))
		return nil
	}); err != nil {
		t.Fatalf("walk dist/codeexec: %v", err)
	}
	if err := filepath.WalkDir(filepath.Join(root, "internal", "assets", "dist", "native_helper"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		current = append(current, filepath.ToSlash(rel))
		return nil
	}); err != nil {
		t.Fatalf("walk dist/native_helper: %v", err)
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

func TestPrivChainsCoveredByBuild(t *testing.T) {
	manifestPath := filepath.Join(repoRoot(t), "internal", "assets", "dist", "sources.sha256")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read %s: %v", manifestPath, err)
	}
	recorded := make(map[string]bool)
	for line := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 {
			recorded[fields[1]] = true
		}
	}
	chains := assets.ListWindowsPrivChains()
	if len(chains) == 0 {
		t.Fatal("no Windows privilege chains registered")
	}
	for _, descriptor := range chains {
		t.Run(descriptor.ID, func(t *testing.T) {
			artifact, err := assets.ResolveWindowsPrivChain(descriptor.ID)
			if err != nil {
				t.Fatalf("ResolveWindowsPrivChain: %v", err)
			}
			if len(artifact.Payload) == 0 || len(artifact.Payload) > descriptor.MaxBytes {
				t.Fatalf("chain payload size = %d, limit = %d", len(artifact.Payload), descriptor.MaxBytes)
			}
			if artifact.SHA256Hex == "" {
				t.Fatal("chain artifact is missing SHA-256")
			}
			embeddedPath := filepath.ToSlash(filepath.Join("internal", "assets", filepath.FromSlash(descriptor.DistPath)))
			if !recorded[embeddedPath] {
				t.Errorf("embedded chain %s missing from sources.sha256", descriptor.DistPath)
			}
			for _, sourcePath := range descriptor.SourcePaths {
				if !recorded[sourcePath] {
					t.Errorf("chain source %s missing from sources.sha256", sourcePath)
				}
			}
		})
	}
}

func TestGitignoreDoesNotIgnoreEmbeddedDist(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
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
		{name: "gui_linux", tags: "", goos: "linux"},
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

func isRegexStartContext(out string) bool {
	trimmed := strings.TrimRight(out, " \t\r\n")
	if trimmed == "" {
		return true
	}
	last := trimmed[len(trimmed)-1]
	switch last {
	case '(', ',', '=', ':', '[', '!', '&', '|', '?', '{', '}', ';', '~', '^', '+', '-', '*', '%':
		return true
	}
	for _, kw := range []string{"return", "case", "throw", "typeof", "void", "delete", "in", "instanceof", "new"} {
		if strings.HasSuffix(trimmed, kw) {
			prefixLen := len(trimmed) - len(kw)
			if prefixLen == 0 {
				return true
			}
			prev := trimmed[prefixLen-1]
			if (prev < 'a' || prev > 'z') && (prev < 'A' || prev > 'Z') && (prev < '0' || prev > '9') && prev != '_' && prev != '$' {
				return true
			}
		}
	}
	return false
}

func stripJSCommentsStringsAndRegex(src string) string {
	replaced := strings.ReplaceAll(src, "<%@", "   ")
	replaced = strings.ReplaceAll(replaced, "<%", "  ")
	replaced = strings.ReplaceAll(replaced, "%>", "  ")

	var out strings.Builder
	out.Grow(len(replaced))
	for i := 0; i < len(replaced); {
		c := replaced[i]
		if c == '/' && i+1 < len(replaced) && replaced[i+1] == '/' {
			for i < len(replaced) && replaced[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(replaced) && replaced[i+1] == '*' {
			i += 2
			for i+1 < len(replaced) && (replaced[i] != '*' || replaced[i+1] != '/') {
				if replaced[i] == '\n' {
					out.WriteByte('\n')
				}
				i++
			}
			if i+1 < len(replaced) {
				i += 2
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote := c
			out.WriteString(`""`)
			i++
			for i < len(replaced) {
				if replaced[i] == '\\' && i+1 < len(replaced) {
					i += 2
					continue
				}
				if replaced[i] == quote {
					i++
					break
				}
				if replaced[i] == '\n' {
					out.WriteByte('\n')
				}
				i++
			}
			continue
		}
		if c == '/' && isRegexStartContext(out.String()) {
			out.WriteString(" /regex/ ")
			i++
			inClass := false
		regexLoop:
			for i < len(replaced) {
				ch := replaced[i]
				if ch == '\\' && i+1 < len(replaced) {
					i += 2
					continue
				}
				switch {
				case ch == '[':
					inClass = true
				case ch == ']':
					inClass = false
				case ch == '/' && !inClass:
					i++
					for i < len(replaced) && (replaced[i] >= 'a' && replaced[i] <= 'z') {
						i++
					}
					break regexLoop
				case ch == '\n':
					out.WriteByte('\n')
					i++
					break regexLoop
				}
				i++
			}
			continue
		}
		out.WriteByte(c)
		i++
	}
	return out.String()
}

func checkClassicASPES3Source(path, text string, allowJScript58JSON bool) error {
	clean := stripJSCommentsStringsAndRegex(text)
	checks := []struct {
		pattern *regexp.Regexp
		reason  string
	}{
		{regexp.MustCompile("`"), "ES6 template literal"},
		{regexp.MustCompile(`\b(?:let|const|class|import|export|async|await|yield)\b`), "ES6+ keyword"},
		{regexp.MustCompile(`=>`), "ES6 arrow function"},
		{regexp.MustCompile(`,\s*[}\]]`), "trailing comma in object/array literal"},
		{regexp.MustCompile(`\b(?:Object\.(?:keys|values|entries|assign|create|defineProperty)|Array\.isArray)\b`), "ES5+ global builtin"},
		{regexp.MustCompile(`\.(?:forEach|map|filter|reduce|some|every|trim|startsWith|endsWith|includes)\s*\(`), "ES5+ prototype method"},
	}
	for _, chk := range checks {
		if loc := chk.pattern.FindString(clean); loc != "" {
			return fmt.Errorf("%s contains non-ES3 %s (%q)", path, chk.reason, strings.TrimSpace(loc))
		}
	}
	if !allowJScript58JSON {
		if loc := regexp.MustCompile(`\bJSON\.(?:parse|stringify)\b`).FindString(clean); loc != "" {
			return fmt.Errorf("%s uses JScript 5.8 %s in asp-universal target", path, loc)
		}
	}
	return nil
}

func TestClassicASPES3SyntaxCompatibility(t *testing.T) {
	root := repoRoot(t)
	connPath := filepath.Join(root, "connectors", "asp", "NoOneConnector.asp")
	connRaw, err := os.ReadFile(connPath)
	if err != nil {
		t.Fatalf("read %s: %v", connPath, err)
	}
	if err := checkClassicASPES3Source("connectors/asp/NoOneConnector.asp", string(connRaw), false); err != nil {
		t.Error(err)
	}

	for _, spec := range assets.AllPluginVariants() {
		if spec.Runtime != "asp" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(spec.SourcePath)))
		if err != nil {
			t.Fatalf("read %s: %v", spec.SourcePath, err)
		}
		allowJSON := !spec.Baseline && (spec.MinMajor > 5 || (spec.MinMajor == 5 && spec.MinMinor >= 8))
		if err := checkClassicASPES3Source(spec.SourcePath, string(raw), allowJSON); err != nil {
			t.Error(err)
		}
	}

	profile := traffic.DefaultTrafficProfile()
	generated, err := scriptgen.GenerateWithTrafficProfile("asp", "standalone", strings.Repeat("01", 32), &profile)
	if err != nil {
		t.Fatalf("generate asp/standalone: %v", err)
	}
	if err := checkClassicASPES3Source("generated asp/standalone", generated.Content, false); err != nil {
		t.Error(err)
	}
}
