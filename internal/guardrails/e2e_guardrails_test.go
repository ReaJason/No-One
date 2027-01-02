package guardrails

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	rePlaywrightSpecArg = regexp.MustCompile(`tests/[A-Za-z0-9._/-]+\.spec\.ts`)
	reGoTestName        = regexp.MustCompile(`\bTest[A-Za-z0-9_]+\b`)
)

func TestAllE2ESpecsCoveredByWorkflows(t *testing.T) {
	root := repoRoot(t)
	actualSpecs := collectE2ESpecs(t, filepath.Join(root, "tests", "e2e"))
	if len(actualSpecs) == 0 {
		t.Fatalf("no Playwright spec files found under e2e/tests")
	}

	headlessSpecs := extractWorkflowJobPlaywrightSpecs(
		t,
		filepath.Join(root, ".github", "workflows", "test.yml"),
		"e2e-headless",
	)
	labSpecs := extractWorkflowJobPlaywrightSpecs(
		t,
		filepath.Join(root, ".github", "workflows", "interop-lab.yml"),
		"lab-e2e",
	)

	if len(headlessSpecs) == 0 {
		t.Fatalf(".github/workflows/test.yml job e2e-headless lists no Playwright specs")
	}
	if len(labSpecs) == 0 {
		t.Fatalf(".github/workflows/interop-lab.yml job lab-e2e lists no Playwright specs")
	}

	actualSet := make(map[string]bool, len(actualSpecs))
	for _, spec := range actualSpecs {
		actualSet[spec] = true
	}

	headlessSet := toUniqueSpecSet(t, ".github/workflows/test.yml (e2e-headless)", headlessSpecs, actualSet)
	labSet := toUniqueSpecSet(t, ".github/workflows/interop-lab.yml (lab-e2e)", labSpecs, actualSet)

	for _, spec := range actualSpecs {
		inHeadless := headlessSet[spec]
		inLab := labSet[spec]
		if !inHeadless && !inLab {
			t.Errorf("e2e/%s is not executed by either test.yml (e2e-headless) or interop-lab.yml (lab-e2e)", spec)
		}
		if inHeadless && inLab {
			t.Errorf("e2e/%s is listed in both test.yml (e2e-headless) and interop-lab.yml (lab-e2e); assign it to one job", spec)
		}
	}
}

func TestAllContainerMatrixSuitesRegisteredInWorkflow(t *testing.T) {
	root := repoRoot(t)
	interopPath := filepath.Join(root, ".github", "workflows", "interop-lab.yml")
	interopRaw, err := os.ReadFile(interopPath)
	if err != nil {
		t.Fatalf("read %s: %v", interopPath, err)
	}
	interopContent := string(interopRaw)

	languageMatrixJobs := []string{
		"java-container-matrix",
		"node-container-matrix",
		"dotnet-container-matrix",
		"php-container-matrix",
	}
	allDockerJobs := append(append([]string(nil), languageMatrixJobs...), "nginx-proxy-integration", "database-integration")

	workflowLangSuites := make(map[string]bool)
	workflowAllSuites := make(map[string]bool)
	for _, jobName := range allDockerJobs {
		lines := extractYAMLJobLines(interopContent, jobName)
		if len(lines) == 0 {
			t.Fatalf("%s: job %q not found", interopPath, jobName)
		}
		for _, rawLine := range lines {
			line := stripYAMLComment(rawLine)
			for _, name := range reGoTestName.FindAllString(line, -1) {
				workflowAllSuites[name] = true
				for _, langJob := range languageMatrixJobs {
					if jobName == langJob {
						workflowLangSuites[name] = true
					}
				}
			}
		}
	}

	justRaw, err := os.ReadFile(filepath.Join(root, "justfile"))
	if err != nil {
		t.Fatalf("read justfile: %v", err)
	}
	justContent := string(justRaw)
	justLangSuites := make(map[string]bool)
	justAllSuites := make(map[string]bool)
	for _, recipe := range []string{"test-matrix-java", "test-matrix-node", "test-matrix-dotnet", "test-matrix-php", "test-nginx"} {
		body := extractJustfileRecipeBody(t, justContent, recipe)
		for _, name := range reGoTestName.FindAllString(body, -1) {
			justAllSuites[name] = true
			if recipe != "test-nginx" {
				justLangSuites[name] = true
			}
		}
	}

	for name := range justAllSuites {
		if !workflowAllSuites[name] {
			t.Errorf("justfile public container matrix suite %s is not registered in .github/workflows/interop-lab.yml", name)
		}
	}
	for name := range workflowLangSuites {
		if !justLangSuites[name] {
			t.Errorf(".github/workflows/interop-lab.yml container matrix suite %s is missing from justfile test-matrix-* recipes", name)
		}
	}

	localProprietarySuites := map[string]bool{
		"TestWebLogicMatrixScriptToDiagnostics":  true,
		"TestWebSphereMatrixScriptToDiagnostics": true,
	}
	matrixEntryHelpers := map[string]bool{
		"requireContainerMatrixTimeoutBudget": true,
		"runJavaContainerMatrix":              true,
		"runPHPContainerMatrix":               true,
		"runSpringMatrix":                     true,
		"runExtendedMatrix":                   true,
		"runNodeMatrix":                       true,
	}

	integrationDir := filepath.Join(root, "tests", "integration")
	entries, err := os.ReadDir(integrationDir)
	if err != nil {
		t.Fatalf("read %s: %v", integrationDir, err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		if strings.HasSuffix(entry.Name(), "_local_matrix_integration_test.go") {
			continue
		}
		filePath := filepath.Join(integrationDir, entry.Name())
		parsed, parseErr := parser.ParseFile(fset, filePath, nil, 0)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", filePath, parseErr)
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Body == nil || !strings.HasPrefix(fn.Name.Name, "Test") {
				continue
			}
			isMatrixTest := false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, isCall := n.(*ast.CallExpr)
				if !isCall {
					return true
				}
				if ident, isIdent := call.Fun.(*ast.Ident); isIdent && matrixEntryHelpers[ident.Name] {
					isMatrixTest = true
					return false
				}
				return true
			})
			if !isMatrixTest {
				continue
			}
			if !workflowAllSuites[fn.Name.Name] && !localProprietarySuites[fn.Name.Name] {
				t.Errorf("tests/integration/%s defines container matrix test %s without registering it in .github/workflows/interop-lab.yml", entry.Name(), fn.Name.Name)
			}
		}
	}
}

func extractJustfileRecipeBody(t *testing.T, content, recipe string) string {
	t.Helper()
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	prefix := recipe + " "
	exact := recipe + ":"
	inRecipe := false
	var out strings.Builder
	for _, line := range lines {
		if !inRecipe {
			if strings.HasPrefix(line, prefix) || strings.HasPrefix(line, exact) {
				inRecipe = true
			}
			continue
		}
		if line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			break
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	if out.Len() == 0 {
		t.Fatalf("justfile recipe %q not found", recipe)
	}
	return out.String()
}

func TestProtectedTestPathsOwnedByCodeowners(t *testing.T) {
	root := repoRoot(t)
	codeownersPath := filepath.Join(root, ".github", "CODEOWNERS")
	raw, err := os.ReadFile(codeownersPath)
	if err != nil {
		t.Fatalf("read .github/CODEOWNERS: %v", err)
	}

	rules := parseCodeownersRules(string(raw))
	requiredPatterns := []string{
		"/.github/CODEOWNERS",
		"/.github/workflows/",
		"/AGENTS.md",
		"/tests/e2e/",
		"/internal/guardrails/",
	}
	for _, pattern := range requiredPatterns {
		owners, ok := rules[pattern]
		if !ok || len(owners) == 0 {
			t.Errorf(".github/CODEOWNERS must define at least one owner for %q", pattern)
		}
	}
}

func TestNoWaitForTimeoutInE2ESpecs(t *testing.T) {
	root := repoRoot(t)
	e2eDir := filepath.Join(root, "tests", "e2e")
	specs := collectE2ESpecs(t, e2eDir)
	for _, relSpec := range specs {
		raw, err := os.ReadFile(filepath.Join(e2eDir, filepath.FromSlash(relSpec)))
		if err != nil {
			t.Fatalf("read e2e/%s: %v", relSpec, err)
		}
		if strings.Contains(string(raw), "waitForTimeout(") {
			t.Errorf("e2e/%s uses waitForTimeout(); replace fixed sleeps with deterministic assertions, expect.poll, or page.clock", relSpec)
		}
	}
}

func TestHeadlessPlaywrightConfigDecoupledFromLabLock(t *testing.T) {
	root := repoRoot(t)
	cfgPath := filepath.Join(root, "tests", "e2e", "playwright.headless.config.ts")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read e2e/playwright.headless.config.ts: %v", err)
	}
	content := string(raw)

	if strings.Contains(content, "labLock") {
		t.Errorf("e2e/playwright.headless.config.ts must not acquire labLock")
	}
	if !strings.Contains(content, "fullyParallel: true") {
		t.Errorf("e2e/playwright.headless.config.ts must enable fullyParallel: true")
	}

	labSpecs := extractWorkflowJobPlaywrightSpecs(
		t,
		filepath.Join(root, ".github", "workflows", "interop-lab.yml"),
		"lab-e2e",
	)
	for _, spec := range labSpecs {
		base := filepath.Base(spec)
		if !strings.Contains(content, base) {
			t.Errorf("e2e/playwright.headless.config.ts must exclude lab spec %q via testIgnore", base)
		}
	}
}

func collectE2ESpecs(t *testing.T, e2eDir string) []string {
	t.Helper()

	testsDir := filepath.Join(e2eDir, "tests")
	var specs []string
	err := filepath.WalkDir(testsDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".spec.ts") {
			return nil
		}
		rel, err := filepath.Rel(e2eDir, path)
		if err != nil {
			return err
		}
		specs = append(specs, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", testsDir, err)
	}
	slices.Sort(specs)
	return specs
}

func extractWorkflowJobPlaywrightSpecs(t *testing.T, workflowPath, jobName string) []string {
	t.Helper()

	raw, err := os.ReadFile(workflowPath)
	if err != nil {
		t.Fatalf("read %s: %v", workflowPath, err)
	}

	jobLines := extractYAMLJobLines(string(raw), jobName)
	if len(jobLines) == 0 {
		t.Fatalf("%s: job %q not found", workflowPath, jobName)
	}

	var specs []string
	inPlaywrightCmd := false
	for _, rawLine := range jobLines {
		line := stripYAMLComment(rawLine)
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			inPlaywrightCmd = false
			continue
		}
		if strings.Contains(trimmed, "playwright test") {
			inPlaywrightCmd = true
		}
		if !inPlaywrightCmd {
			continue
		}
		specs = append(specs, rePlaywrightSpecArg.FindAllString(trimmed, -1)...)
		if !strings.HasSuffix(trimmed, `\`) {
			inPlaywrightCmd = false
		}
	}
	return specs
}

func extractYAMLJobLines(content, jobName string) []string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	inJobs := false
	inTargetJob := false
	targetHeader := "  " + jobName + ":"
	var collected []string

	for _, line := range lines {
		if !inJobs {
			if strings.TrimSpace(line) == "jobs:" && !strings.HasPrefix(line, " ") {
				inJobs = true
			}
			continue
		}
		if line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "#") {
			break
		}
		if !inTargetJob {
			if line == targetHeader {
				inTargetJob = true
			}
			continue
		}
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") && strings.HasSuffix(trimmed, ":") {
				break
			}
		}
		collected = append(collected, line)
	}
	return collected
}

func stripYAMLComment(line string) string {
	before, _, ok := strings.Cut(line, "#")
	if !ok {
		return line
	}
	return before
}

func toUniqueSpecSet(t *testing.T, source string, specs []string, actualSet map[string]bool) map[string]bool {
	t.Helper()

	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		if seen[spec] {
			t.Errorf("%s lists duplicate Playwright spec %q", source, spec)
		}
		seen[spec] = true
		if !actualSet[spec] {
			t.Errorf("%s references missing Playwright spec e2e/%s", source, spec)
		}
	}
	return seen
}

func parseCodeownersRules(content string) map[string][]string {
	rules := make(map[string][]string)
	for rawLine := range strings.SplitSeq(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pattern := fields[0]
		var owners []string
		for _, token := range fields[1:] {
			if strings.HasPrefix(token, "#") {
				break
			}
			if strings.HasPrefix(token, "@") || strings.Contains(token, "@") {
				owners = append(owners, token)
			}
		}
		if len(owners) > 0 {
			rules[pattern] = owners
		}
	}
	return rules
}
