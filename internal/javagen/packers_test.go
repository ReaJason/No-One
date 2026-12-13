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

func packerCatalogJSON(categories []PackerCategory) string {
	raw, _ := json.Marshal(packerCatalogResponse{
		SchemaVersion: SchemaVersion,
		Packers:       categories,
	})
	return string(raw)
}

func TestPackerCatalogMock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock POSIX script test runs on unix")
	}
	var flagsFile string
	dir := t.TempDir()
	payload := packerCatalogJSON([]PackerCategory{
		{Name: "JSP", Children: nil},
		{Name: "GzipBase64", Children: []string{"GzipBase64", "GzipBase64JSP"}},
	})
	script := strings.Join([]string{
		"for flag in \"$@\"; do printf '%s\\n' \"$flag\"; done > \"" + filepath.Join(dir, "flags.txt") + "\"",
		"cat >/dev/null",
		"printf '%s\\n' '" + payload + "'",
	}, "\n")
	setupMockJavagenDir(t, script)
	flagsFile = filepath.Join(dir, "flags.txt")

	got, err := NewRunner().PackerCatalog(context.Background())
	if err != nil {
		t.Fatalf("PackerCatalog failed: %v", err)
	}
	if len(got) != 2 || got[1].Children[1] != "GzipBase64JSP" {
		t.Fatalf("unexpected catalog: %+v", got)
	}
	flags, err := os.ReadFile(flagsFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		packerCatalogFlag,
		"--add-opens",
		"java.base/java.util=ALL-UNNAMED",
		"--add-exports",
		"java.xml/com.sun.org.apache.xalan.internal.xsltc.trax=ALL-UNNAMED",
	} {
		if !strings.Contains(string(flags), want+"\n") {
			t.Fatalf("java invocation missing %q: %s", want, flags)
		}
	}
}

func TestPackerCatalogCachesPerRuntime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock POSIX script test runs on unix")
	}
	dir := t.TempDir()
	counter := filepath.Join(dir, "calls.txt")
	script := strings.Join([]string{
		"printf 'x' >> \"" + counter + "\"",
		"cat >/dev/null",
		"printf '%s\\n' '" + packerCatalogJSON([]PackerCategory{{Name: "JSP"}}) + "'",
	}, "\n")
	setupMockJavagenDir(t, script)

	runner := NewRunner()
	first, err := runner.PackerCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	first[0].Name = "mutated"
	second, err := runner.PackerCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if string(calls) != "x" {
		t.Fatalf("expected one java invocation, got %q", calls)
	}
	if second[0].Name != "JSP" {
		t.Fatalf("catalog cache leaked caller mutation: %+v", second)
	}
}

func TestPackerCatalogRejectsInvalidPayload(t *testing.T) {
	response := packerCatalogResponse{
		SchemaVersion: SchemaVersion,
		Packers:       []PackerCategory{{Name: "JSP"}, {Name: "JSP"}},
	}
	if err := validatePackerCatalog(response); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("expected ErrIntegrity for duplicate category, got %v", err)
	}
	response.Packers = []PackerCategory{{Name: "Unsafe Name"}}
	if err := validatePackerCatalog(response); err != nil {
		t.Fatalf("category names need not match packer identifier charset: %v", err)
	}
	response.Packers = []PackerCategory{{Name: "JSP", Children: []string{"bad-name"}}}
	if err := validatePackerCatalog(response); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("expected ErrIntegrity for invalid child, got %v", err)
	}
	response.Packers = nil
	if err := validatePackerCatalog(response); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("expected ErrIntegrity for empty catalog, got %v", err)
	}
	response.Packers = []PackerCategory{{Name: "JSP"}}
	response.SchemaVersion = "other"
	if err := validatePackerCatalog(response); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("expected ErrIntegrity for schema mismatch, got %v", err)
	}
}
