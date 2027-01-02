package guardrails

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func parseNonTestPackageASTFiles(t *testing.T, fset *token.FileSet, pkgDir string) []*ast.File {
	t.Helper()
	entries, err := os.ReadDir(pkgDir)
	if err != nil {
		t.Fatalf("read dir %s: %v", pkgDir, err)
	}
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		full := filepath.Join(pkgDir, name)
		f, parseErr := parser.ParseFile(fset, full, nil, 0)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", full, parseErr)
		}
		files = append(files, f)
	}
	return files
}

func validatePackageDelegatesToSecurityGuardAST(pkgLabel string, files []*ast.File, guardImportPath string) []string {
	defaultAlias := path.Base(guardImportPath)
	imported := false
	called := false
	var violations []string

	for _, f := range files {
		localAliases := make(map[string]bool)
		for _, imp := range f.Imports {
			impPath := strings.Trim(imp.Path.Value, `"`)
			if impPath != guardImportPath {
				continue
			}
			imported = true
			switch {
			case imp.Name == nil:
				localAliases[defaultAlias] = true
			case imp.Name.Name == "_":
				violations = append(violations, fmt.Sprintf("%s blank-imports %q without invoking its security boundary helpers", pkgLabel, guardImportPath))
			case imp.Name.Name == ".":
				violations = append(violations, fmt.Sprintf("%s dot-imports %q; use explicit package qualification", pkgLabel, guardImportPath))
			default:
				localAliases[imp.Name.Name] = true
			}
		}
		if len(localAliases) == 0 {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkgIdent, ok := sel.X.(*ast.Ident)
			if ok && localAliases[pkgIdent.Name] && sel.Sel != nil && ast.IsExported(sel.Sel.Name) {
				called = true
				return false
			}
			return true
		})
	}

	if !imported {
		violations = append(violations, fmt.Sprintf("%s must import %q rather than re-implementing low-level security boundary checks", pkgLabel, guardImportPath))
	} else if !called && len(violations) == 0 {
		violations = append(violations, fmt.Sprintf("%s imports %q but never calls any exported %s function in its AST", pkgLabel, guardImportPath, defaultAlias))
	}
	return violations
}

func validateLeafSecurityPackageImportsAST(pkgLabel string, files []*ast.File) []string {
	forbiddenPrefixes := []string{
		"noone/internal/app",
		"noone/internal/webapi",
		"noone/internal/mcpserver",
		"noone/internal/store",
		"noone/internal/comm",
	}
	var violations []string
	for _, f := range files {
		for _, imp := range f.Imports {
			impPath := strings.Trim(imp.Path.Value, `"`)
			for _, prefix := range forbiddenPrefixes {
				if impPath == prefix || strings.HasPrefix(impPath, prefix+"/") {
					violations = append(violations, fmt.Sprintf("leaf security boundary package %s must not import higher-level package %q", pkgLabel, impPath))
				}
			}
		}
	}
	slices.Sort(violations)
	return violations
}

func validateNoRogueAllowedRootsImplementationsAST(t *testing.T, fset *token.FileSet, root string) []string {
	t.Helper()
	allowedBoundaryDirs := map[string]bool{
		"internal/pathguard":         true,
		"internal/fsmanager":         true,
		"internal/httpdownload":      true,
		"internal/javaexec":          true,
		"internal/dotnetexec":        true,
		"internal/desktopscreenshot": true,
		"internal/dbmanager":         true,
	}
	guardedFuncs := map[string]bool{
		"CheckAllowedRoots": true,
		"PathWithinAnyRoot": true,
	}

	var violations []string
	for _, sub := range []string{"cmd", "internal"} {
		walkErr := filepath.WalkDir(filepath.Join(root, sub), func(filePath string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(filePath, ".go") || strings.HasSuffix(filePath, "_test.go") {
				return nil
			}
			relFile, _ := filepath.Rel(root, filePath)
			relSlash := filepath.ToSlash(relFile)
			relDir := path.Dir(relSlash)
			if allowedBoundaryDirs[relDir] {
				return nil
			}

			f, parseErr := parser.ParseFile(fset, filePath, nil, 0)
			if parseErr != nil {
				t.Fatalf("parse %s: %v", relSlash, parseErr)
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv != nil || fn.Name == nil {
					continue
				}
				if guardedFuncs[fn.Name.Name] {
					violations = append(violations, fmt.Sprintf("%s declares top-level %s outside internal/pathguard and authorized domain boundary adapters", relSlash, fn.Name.Name))
				}
			}
			return nil
		})
		if walkErr != nil {
			t.Fatalf("walk %s: %v", sub, walkErr)
		}
	}
	slices.Sort(violations)
	return violations
}

func TestSecurityBoundaryCentralizationAST(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()

	t.Run("allowed_roots_containment_via_pathguard", func(t *testing.T) {
		pathguardDir := filepath.Join(root, "internal", "pathguard")
		if _, err := os.Stat(pathguardDir); err != nil {
			t.Fatalf("stat internal/pathguard: %v", err)
		}
		pgFiles := parseNonTestPackageASTFiles(t, fset, pathguardDir)
		if len(pgFiles) == 0 {
			t.Fatal("internal/pathguard contains zero non-test Go files")
		}
		for _, v := range validateLeafSecurityPackageImportsAST("internal/pathguard", pgFiles) {
			t.Error(v)
		}

		for _, relPkg := range []string{
			"internal/fsmanager",
			"internal/httpdownload",
			"internal/javaexec",
			"internal/dotnetexec",
		} {
			pkgFiles := parseNonTestPackageASTFiles(t, fset, filepath.Join(root, filepath.FromSlash(relPkg)))
			for _, v := range validatePackageDelegatesToSecurityGuardAST(relPkg, pkgFiles, "noone/internal/pathguard") {
				t.Error(v)
			}
		}

		for _, v := range validateNoRogueAllowedRootsImplementationsAST(t, fset, root) {
			t.Error(v)
		}
	})

	t.Run("loopback_host_origin_via_netguard", func(t *testing.T) {
		netguardDir := filepath.Join(root, "internal", "netguard")
		if _, err := os.Stat(netguardDir); err != nil {
			t.Fatalf("stat internal/netguard: %v", err)
		}
		ngFiles := parseNonTestPackageASTFiles(t, fset, netguardDir)
		if len(ngFiles) == 0 {
			t.Fatal("internal/netguard contains zero non-test Go files")
		}
		for _, v := range validateLeafSecurityPackageImportsAST("internal/netguard", ngFiles) {
			t.Error(v)
		}

		for _, relPkg := range []string{
			"cmd/noone-desktop",
			"internal/webapi",
			"internal/mcpserver",
		} {
			pkgFiles := parseNonTestPackageASTFiles(t, fset, filepath.Join(root, filepath.FromSlash(relPkg)))
			for _, v := range validatePackageDelegatesToSecurityGuardAST(relPkg, pkgFiles, "noone/internal/netguard") {
				t.Error(v)
			}
		}
	})
}

func TestSecurityBoundaryASTValidatorPositiveAndNegative(t *testing.T) {
	fset := token.NewFileSet()
	mustParse := func(src string) []*ast.File {
		t.Helper()
		f, err := parser.ParseFile(fset, "sample.go", src, 0)
		if err != nil {
			t.Fatalf("parse sample: %v", err)
		}
		return []*ast.File{f}
	}

	okCaller := mustParse(`package fsmanager
import "noone/internal/pathguard"
func CheckAllowedRoots(target string, roots []string) error {
	return pathguard.CheckAllowedRoots(target, roots)
}
`)
	if vs := validatePackageDelegatesToSecurityGuardAST("internal/fsmanager", okCaller, "noone/internal/pathguard"); len(vs) != 0 {
		t.Fatalf("unexpected violations on valid pathguard delegation: %v", vs)
	}

	noImportCaller := mustParse(`package fsmanager
func CheckAllowedRoots(target string, roots []string) error { return nil }
`)
	if vs := validatePackageDelegatesToSecurityGuardAST("internal/fsmanager", noImportCaller, "noone/internal/pathguard"); len(vs) == 0 {
		t.Fatal("expected violation when package omits noone/internal/pathguard import")
	}

	blankImportCaller := mustParse(`package fsmanager
import _ "noone/internal/pathguard"
func CheckAllowedRoots(target string, roots []string) error { return nil }
`)
	if vs := validatePackageDelegatesToSecurityGuardAST("internal/fsmanager", blankImportCaller, "noone/internal/pathguard"); len(vs) == 0 {
		t.Fatal("expected violation when package blank-imports noone/internal/pathguard")
	}

	okLeaf := mustParse(`package pathguard
import (
	"path/filepath"
	"strings"
)
func Clean(p string) string { return strings.TrimSpace(filepath.Clean(p)) }
`)
	if vs := validateLeafSecurityPackageImportsAST("internal/pathguard", okLeaf); len(vs) != 0 {
		t.Fatalf("unexpected leaf package violations: %v", vs)
	}

	badLeaf := mustParse(`package netguard
import "noone/internal/webapi"
var _ = webapi.New
`)
	if vs := validateLeafSecurityPackageImportsAST("internal/netguard", badLeaf); len(vs) == 0 {
		t.Fatal("expected violation when leaf security package imports noone/internal/webapi")
	}
}
