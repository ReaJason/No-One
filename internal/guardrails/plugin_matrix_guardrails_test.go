package guardrails

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"noone/internal/assets"
)

type pluginMatrixSpec struct {
	runtime            string
	targetOS           string
	variantMapFile     string
	variantMapNames    []string
	suiteFile          string
	suiteFunc          string
	lifecycleFunc      string
	apcuEdgeFile       string
	apcuEdgeFunc       string
	apcuHelperPrefixes []string
}

var fullPluginMatrixSpecs = []pluginMatrixSpec{
	{
		runtime:         "java",
		targetOS:        assets.OSLinux,
		variantMapFile:  "tests/integration/tomcat_matrix_integration_test.go",
		variantMapNames: []string{"java5PluginVariants", "java8LinuxPluginVariants", "java11LinuxPluginVariants"},
		suiteFile:       "tests/integration/java_plugin_matrix_helpers_test.go",
		suiteFunc:       "runJavaMatrixFullPluginsSuite",
		lifecycleFunc:   "assertJavaMatrixPluginLifecycle",
	},
	{
		runtime:         "dotnet",
		targetOS:        assets.OSLinux,
		variantMapFile:  "tests/integration/dotnet_matrix_helpers_test.go",
		variantMapNames: []string{"dotnet35PluginVariants", "dotnet8LinuxPluginVariants"},
		suiteFile:       "tests/integration/dotnet_plugin_matrix_helpers_test.go",
		suiteFunc:       "runDotNetMatrixFullPluginsSuite",
		lifecycleFunc:   "assertDotNetMatrixPluginLifecycle",
	},
	{
		runtime:         "nodejs",
		variantMapFile:  "tests/integration/node_matrix_integration_test.go",
		variantMapNames: []string{"node16PluginVariants", "node20LinuxPluginVariants"},
		suiteFile:       "tests/integration/node_plugin_matrix_helpers_test.go",
		suiteFunc:       "runNodeFullPluginsSuite",
		lifecycleFunc:   "assertNodeMatrixPluginLifecycle",
	},
	{
		runtime:            "php",
		variantMapFile:     "tests/integration/php_matrix_helpers_test.go",
		variantMapNames:    []string{"php53PluginVariants", "php80LinuxPluginVariants"},
		suiteFile:          "tests/integration/php_plugin_matrix_helpers_test.go",
		suiteFunc:          "runPHPMatrixFullPluginsSuite",
		lifecycleFunc:      "assertPHPMatrixPluginLifecycle",
		apcuEdgeFile:       "tests/integration/php_sapi_matrix_integration_test.go",
		apcuEdgeFunc:       "runPHPEdgeAPCuSharedCache",
		apcuHelperPrefixes: []string{"assertPHPMatrix", "assertMatrix"},
	},
}

var windowsOnlyPluginSuiteSpecs = map[string]struct {
	suiteFile        string
	verificationKind string
	verifyFunc       string
	requiredCalls    []string
	requiredLiterals []string
}{
	"dotnet/" + assets.PluginIDPrivCore: {
		suiteFile:        "tests/integration/windows_iis_privilege_integration_test.go",
		verificationKind: "internal_plugin_isolation",
		verifyFunc:       "verifyWindowsLabInternalPluginIsolation",
		requiredCalls:    []string{"ListSitePlugins", "LoadSitePlugin", "UnloadSitePlugin", "ExecSitePlugin"},
	},
	"java/" + assets.PluginIDPrivCore: {
		suiteFile:        "tests/integration/windows_iis_privilege_integration_test.go",
		verificationKind: "internal_plugin_isolation",
		verifyFunc:       "verifyWindowsLabInternalPluginIsolation",
		requiredCalls:    []string{"ListSitePlugins", "LoadSitePlugin", "UnloadSitePlugin", "ExecSitePlugin"},
	},
	"dotnet/" + assets.PluginIDDesktopScreenshot: {
		suiteFile:        "tests/integration/windows_iis_privilege_integration_test.go",
		verificationKind: "feature_lifecycle",
		verifyFunc:       "verifyWindowsLabDesktopScreenshot",
		requiredCalls:    []string{"ListSitePlugins", "LoadSitePlugin", "UnloadSitePlugin", "ExecSitePlugin"},
		requiredLiterals: []string{"net35-windows", "net8-windows", "probe", "capture", "unsupported_session"},
	},
}

// TestBuiltinPluginsCoveredByFullPluginIntegrationSuites enforces the repository rule
// that every builtin plugin registered in internal/assets/variants.go must be added to
// every supported runtime's full-plugin integration test suite (variant maps, action
// subtest in run*FullPluginsSuite, remote cache check in assert*PluginLifecycle, and
// PHP APCu shared-cache coverage).
func TestBuiltinPluginsCoveredByFullPluginIntegrationSuites(t *testing.T) {
	root := repoRoot(t)
	pluginConstToID := parseAssetsPluginIDConstants(t, filepath.Join(root, "internal", "assets", "variants.go"))

	pluginsByRuntime := make(map[string]map[string][]assets.PluginVariantSpec)
	for _, spec := range assets.AllPluginVariants() {
		if pluginsByRuntime[spec.Runtime] == nil {
			pluginsByRuntime[spec.Runtime] = make(map[string][]assets.PluginVariantSpec)
		}
		pluginsByRuntime[spec.Runtime][spec.PluginID] = append(pluginsByRuntime[spec.Runtime][spec.PluginID], spec)
	}

	for _, matrix := range fullPluginMatrixSpecs {
		t.Run(matrix.runtime, func(t *testing.T) {
			supported := pluginsByRuntime[matrix.runtime]
			if len(supported) == 0 {
				t.Fatalf("no builtin plugins registered for runtime %q", matrix.runtime)
			}
			supportedIDs := sortedMapKeys(supported)
			expectedPluginIDs := make([]string, 0, len(supportedIDs))
			internalDotNetPluginIDs := make([]string, 0)
			for _, pluginID := range supportedIDs {
				if matrix.targetOS != "" && !pluginVariantsSupportOS(supported[pluginID], matrix.targetOS) {
					assertWindowsOnlyPluginSuiteCoverage(t, root, matrix.runtime, pluginID)
					continue
				}
				if isInternalDotNetContainerPlugin(pluginID) {
					internalDotNetPluginIDs = append(internalDotNetPluginIDs, pluginID)
					continue
				}
				expectedPluginIDs = append(expectedPluginIDs, pluginID)
			}
			if matrix.runtime == "dotnet" {
				assertDotNetContainerPluginSuiteCoverage(t, root, internalDotNetPluginIDs)
			}

			// 1. Every expectedPluginVariants map covers every builtin plugin for this runtime with a valid variant ID.
			variantFile := parseGoFile(t, filepath.Join(root, filepath.FromSlash(matrix.variantMapFile)))
			for _, mapName := range matrix.variantMapNames {
				gotMap := extractStringMapLiteral(t, variantFile, mapName, pluginConstToID)
				for _, pluginID := range expectedPluginIDs {
					variantID, ok := gotMap[pluginID]
					if !ok {
						t.Errorf("%s: %s is missing builtin plugin %q", matrix.variantMapFile, mapName, pluginID)
						continue
					}
					if !pluginHasVariant(supported[pluginID], variantID) {
						t.Errorf("%s: %s[%q] = %q is not a registered variant for runtime %q", matrix.variantMapFile, mapName, pluginID, variantID, matrix.runtime)
					}
				}
				for pluginID := range gotMap {
					if _, ok := supported[pluginID]; !ok {
						t.Errorf("%s: %s references unknown plugin %q for runtime %q", matrix.variantMapFile, mapName, pluginID, matrix.runtime)
					}
				}
			}

			// 2. run*FullPluginsSuite registers t.Run("<plugin_subtest>", ...) for every non-diag.sys_info plugin.
			suiteFile := parseGoFile(t, filepath.Join(root, filepath.FromSlash(matrix.suiteFile)))
			suiteFn := findFuncDecl(t, suiteFile, matrix.suiteFunc, matrix.suiteFile)
			subtests := collectSubtestNames(suiteFn)
			for _, pluginID := range expectedPluginIDs {
				if pluginID == assets.PluginIDDiagSysInfo {
					continue
				}
				wantSubtest := strings.ReplaceAll(pluginID, ".", "_")
				if !subtests[wantSubtest] {
					t.Errorf("%s: %s is missing t.Run(%q, ...) full-plugin test case for builtin plugin %q", matrix.suiteFile, matrix.suiteFunc, wantSubtest, pluginID)
				}
			}

			// 3. assert*PluginLifecycle checks every builtin plugin in the remote cache after suite execution.
			lifecycleFn := findFuncDecl(t, suiteFile, matrix.lifecycleFunc, matrix.suiteFile)
			referencedPlugins := collectReferencedPluginIDs(lifecycleFn, pluginConstToID)
			for _, pluginID := range expectedPluginIDs {
				if !referencedPlugins[pluginID] {
					t.Errorf("%s: %s does not verify remote cache lifecycle for builtin plugin %q", matrix.suiteFile, matrix.lifecycleFunc, pluginID)
				}
			}

			// 4. PHP APCu shared-cache scenario exercises the exact same action helpers as the full suite.
			if matrix.apcuEdgeFile != "" {
				suiteHelpers := collectCalledFuncNamesWithPrefixes(suiteFn, matrix.apcuHelperPrefixes)
				edgeFile := parseGoFile(t, filepath.Join(root, filepath.FromSlash(matrix.apcuEdgeFile)))
				edgeFn := findFuncDecl(t, edgeFile, matrix.apcuEdgeFunc, matrix.apcuEdgeFile)
				edgeHelpers := collectCalledFuncNamesWithPrefixes(edgeFn, matrix.apcuHelperPrefixes)
				for _, helper := range suiteHelpers {
					switch helper {
					case "assertPHPMatrixPluginDiag", "assertMatrixPluginDispatch", "assertPHPMatrixPluginDispatch":
						continue
					}
					if !slices.Contains(edgeHelpers, helper) {
						t.Errorf("%s: %s is missing call to %s (required to cover all builtin plugins in APCu cache)", matrix.apcuEdgeFile, matrix.apcuEdgeFunc, helper)
					}
				}
			}
		})
	}
}

func assertDotNetContainerPluginSuiteCoverage(t *testing.T, root string, pluginIDs []string) {
	t.Helper()
	rel := "tests/integration/dotnet_container_integration_test.go"
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	text := string(raw)
	for _, pluginID := range pluginIDs {
		constName := map[string]string{
			"dotnet.container.probe":            "InternalProbePluginID",
			"dotnet.container.aspnet_framework": "InternalAspNetFrameworkID",
			"dotnet.container.mvc":              "InternalMVCID",
			"dotnet.container.aspnet_core":      "InternalAspNetCoreID",
		}[pluginID]
		if constName == "" {
			t.Errorf("internal .NET container plugin %q has no integration coverage mapping", pluginID)
			continue
		}
		if !strings.Contains(text, "dotnetcontainer."+constName) {
			t.Errorf("%s does not reference dotnetcontainer.%s for internal plugin %q", rel, constName, pluginID)
		}
	}
	for _, symbol := range []string{"InspectDotNetContainer", "RemoveDotNetComponent"} {
		if !strings.Contains(text, symbol) {
			t.Errorf("%s does not exercise %s for dotnet.container", rel, symbol)
		}
	}
}

func assertWindowsOnlyPluginSuiteCoverage(t *testing.T, root, runtime, pluginID string) {
	t.Helper()
	key := runtime + "/" + pluginID
	spec, ok := windowsOnlyPluginSuiteSpecs[key]
	if !ok {
		t.Errorf("non-Linux builtin plugin %q (runtime %q) has no Windows integration suite guardrail registered in windowsOnlyPluginSuiteSpecs", pluginID, runtime)
		return
	}
	suiteFile := parseGoFile(t, filepath.Join(root, filepath.FromSlash(spec.suiteFile)))
	if spec.verificationKind == "" {
		t.Errorf("%s: windows-only spec for %q is missing verificationKind", spec.suiteFile, pluginID)
		return
	}
	verifyFn := findFuncDecl(t, suiteFile, spec.verifyFunc, spec.suiteFile)
	if !fileCallsFunc(suiteFile, spec.verifyFunc) {
		t.Errorf("%s defines %s for %q but never calls it", spec.suiteFile, spec.verifyFunc, pluginID)
	}
	calledSelectors := collectCalledSelectorNames(verifyFn)
	for _, wantCall := range spec.requiredCalls {
		if !calledSelectors[wantCall] {
			t.Errorf("%s: %s (%s) must call %s for %q", spec.suiteFile, spec.verifyFunc, spec.verificationKind, wantCall, pluginID)
		}
	}
	literals := collectStringLiterals(verifyFn)
	for _, wantLiteral := range spec.requiredLiterals {
		if !literals[wantLiteral] {
			t.Errorf("%s: %s (%s) must verify literal %q for %q", spec.suiteFile, spec.verifyFunc, spec.verificationKind, wantLiteral, pluginID)
		}
	}
}

func collectStringLiterals(fn *ast.FuncDecl) map[string]bool {
	seen := make(map[string]bool)
	if fn == nil || fn.Body == nil {
		return seen
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		literal, ok := n.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			return true
		}
		if value, err := strconv.Unquote(literal.Value); err == nil {
			seen[value] = true
		}
		return true
	})
	return seen
}

func fileCallsFunc(file *ast.File, funcName string) bool {
	found := false
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name == funcName || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if ident, ok := call.Fun.(*ast.Ident); ok && ident.Name == funcName {
				found = true
				return false
			}
			return true
		})
		if found {
			return true
		}
	}
	return false
}

func collectCalledSelectorNames(fn *ast.FuncDecl) map[string]bool {
	seen := make(map[string]bool)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			seen[sel.Sel.Name] = true
		}
		return true
	})
	return seen
}

func pluginVariantsSupportOS(variants []assets.PluginVariantSpec, targetOS string) bool {
	for _, spec := range variants {
		if len(spec.OSFamilies) == 0 {
			return true
		}
		for _, family := range spec.OSFamilies {
			if family == targetOS || family == assets.OSUnix {
				return true
			}
		}
	}
	return false
}

func pluginHasVariant(variants []assets.PluginVariantSpec, variantID string) bool {
	for _, spec := range variants {
		if spec.VariantID == variantID {
			return true
		}
	}
	return false
}

func parseGoFile(t *testing.T, path string) *ast.File {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return file
}

func parseAssetsPluginIDConstants(t *testing.T, variantsPath string) map[string]string {
	t.Helper()
	file := parseGoFile(t, variantsPath)
	out := make(map[string]string)
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "PluginID") || i >= len(vs.Values) {
					continue
				}
				if val, ok := unquoteStringExpr(vs.Values[i]); ok {
					out[name.Name] = val
				}
			}
		}
	}
	if len(out) == 0 {
		t.Fatalf("no PluginID* constants found in %s", variantsPath)
	}
	return out
}

func extractStringMapLiteral(t *testing.T, file *ast.File, varName string, pluginConstToID map[string]string) map[string]string {
	t.Helper()
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if name.Name != varName || i >= len(vs.Values) {
					continue
				}
				comp, ok := vs.Values[i].(*ast.CompositeLit)
				if !ok {
					t.Fatalf("var %s is not a composite literal", varName)
				}
				res := make(map[string]string, len(comp.Elts))
				for _, elt := range comp.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					key, ok := resolvePluginIDExpr(kv.Key, pluginConstToID)
					if !ok {
						continue
					}
					val, ok := unquoteStringExpr(kv.Value)
					if !ok {
						continue
					}
					res[key] = val
				}
				return res
			}
		}
	}
	t.Fatalf("map var %q not found", varName)
	return nil
}

func findFuncDecl(t *testing.T, file *ast.File, funcName, relPath string) *ast.FuncDecl {
	t.Helper()
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Name.Name == funcName {
			return fn
		}
	}
	t.Fatalf("func %s not found in %s", funcName, relPath)
	return nil
}

func collectSubtestNames(fn *ast.FuncDecl) map[string]bool {
	names := make(map[string]bool)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 1 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Run" {
			return true
		}
		if name, ok := unquoteStringExpr(call.Args[0]); ok {
			names[name] = true
		}
		return true
	})
	return names
}

func collectReferencedPluginIDs(fn *ast.FuncDecl, pluginConstToID map[string]string) map[string]bool {
	refs := make(map[string]bool)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		expr, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		if id, ok := resolvePluginIDExpr(expr, pluginConstToID); ok {
			refs[id] = true
		}
		return true
	})
	return refs
}

func collectCalledFuncNamesWithPrefixes(fn *ast.FuncDecl, prefixes []string) []string {
	seen := make(map[string]bool)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		ident, ok := call.Fun.(*ast.Ident)
		if !ok {
			return true
		}
		for _, prefix := range prefixes {
			if strings.HasPrefix(ident.Name, prefix) {
				seen[ident.Name] = true
				break
			}
		}
		return true
	})
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func resolvePluginIDExpr(expr ast.Expr, pluginConstToID map[string]string) (string, bool) {
	if s, ok := unquoteStringExpr(expr); ok {
		return s, true
	}
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		if pkgIdent, ok := sel.X.(*ast.Ident); ok && pkgIdent.Name == "assets" {
			if id, exists := pluginConstToID[sel.Sel.Name]; exists {
				return id, true
			}
		}
	}
	return "", false
}

func unquoteStringExpr(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return s, true
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
