package guardrails

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

var (
	reNeedsResultExpr = regexp.MustCompile(`\$\{\{\s*needs\.([A-Za-z0-9_-]+)\.result\s*\}\}`)
	rePinnedActionRef = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_./-]+)?@[0-9a-f]{40}$`)
	reBlockScalarLine = regexp.MustCompile(`:\s*[|>][+-]?\d*$`)
)

func TestWorkflowExternalActionsPinnedToCommitSHA(t *testing.T) {
	root := repoRoot(t)
	workflowsDir := filepath.Join(root, ".github", "workflows")
	entries, err := os.ReadDir(workflowsDir)
	if err != nil {
		t.Fatalf("read %s: %v", workflowsDir, err)
	}

	scanned := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml") {
			continue
		}
		scanned++
		relPath := filepath.ToSlash(filepath.Join(".github", "workflows", name))
		raw, err := os.ReadFile(filepath.Join(workflowsDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", relPath, err)
		}
		for _, violation := range findUnpinnedWorkflowActions(relPath, string(raw)) {
			t.Error(violation)
		}
	}

	if scanned == 0 {
		t.Fatalf("no workflow files found under %s", workflowsDir)
	}
}

func TestWorkflowActionPinValidatorPositiveAndNegative(t *testing.T) {
	t.Run("accepts pinned external actions and ignores local and docker directives", func(t *testing.T) {
		workflow := strings.Join([]string{
			"jobs:",
			"  reusable:",
			"    uses: ./.github/workflows/package.yml",
			"  build:",
			"    steps:",
			"      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1",
			"      - name: Restore cache",
			"        uses: actions/cache/restore@55cc8345863c7cc4c66a329aec7e433d2d1c52a9 # v6.1.0",
			"      - uses: gradle/actions/setup-gradle@e8fca55a592a1b6a1217db26eec54c8faaf5aceb # v6.5.0",
			`      - uses: "pnpm/action-setup@73e46992e05b19abd31f2f3c20e0e7370d762115" # v6.1.1`,
			"      - uses: ./local-composite-action",
			"      - uses: docker://alpine:3.20",
			"      - name: Script mentioning uses",
			"        run: |",
			"          echo 'uses: actions/checkout@v7'",
			"          uses: not-a-step@v1",
		}, "\n")

		violations := findUnpinnedWorkflowActions(".github/workflows/valid.yml", workflow)
		if len(violations) != 0 {
			t.Fatalf("expected no violations, got: %v", violations)
		}
	})

	t.Run("rejects mutable tags, branches, short or uppercase SHAs, and missing refs", func(t *testing.T) {
		workflow := strings.Join([]string{
			"jobs:",
			"  build:",
			"    steps:",
			"      - uses: actions/checkout@v7",
			"      - uses: actions/setup-go@v7.1.0",
			"      - uses: gradle/actions/setup-gradle@main",
			"      - uses: pnpm/action-setup@73e4699",
			"      - uses: actions/checkout@3D3C42E5AAC5BA805825DA76410C181273BA90B1",
			"      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1a",
			"      - uses: actions/checkout",
		}, "\n")

		violations := findUnpinnedWorkflowActions(".github/workflows/invalid.yml", workflow)
		if len(violations) != 7 {
			t.Fatalf("expected 7 violations, got %d: %v", len(violations), violations)
		}
		wantSubstrings := []string{
			".github/workflows/invalid.yml:4:",
			".github/workflows/invalid.yml:5:",
			".github/workflows/invalid.yml:6:",
			".github/workflows/invalid.yml:7:",
			".github/workflows/invalid.yml:8:",
			".github/workflows/invalid.yml:9:",
			".github/workflows/invalid.yml:10:",
		}
		for i, want := range wantSubstrings {
			if !strings.Contains(violations[i], want) {
				t.Errorf("violation[%d] = %q, want substring %q", i, violations[i], want)
			}
		}
	})
}

func findUnpinnedWorkflowActions(relPath, content string) []string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var violations []string
	inBlockScalar := false
	blockParentIndent := 0

	for idx, rawLine := range lines {
		indent := len(rawLine) - len(strings.TrimLeft(rawLine, " "))
		if inBlockScalar {
			if strings.TrimSpace(rawLine) == "" || indent > blockParentIndent {
				continue
			}
			inBlockScalar = false
		}

		line := strings.TrimSpace(stripYAMLComment(rawLine))
		if line == "" {
			continue
		}
		if reBlockScalarLine.MatchString(line) {
			inBlockScalar = true
			blockParentIndent = indent
			continue
		}

		candidate := line
		if after, ok := strings.CutPrefix(candidate, "- "); ok {
			candidate = strings.TrimSpace(after)
		}
		afterUses, ok := strings.CutPrefix(candidate, "uses:")
		if !ok {
			continue
		}

		ref := strings.TrimSpace(afterUses)
		ref = strings.Trim(ref, `"'`)
		if ref == "" || strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "docker://") {
			continue
		}
		if !rePinnedActionRef.MatchString(ref) {
			violations = append(violations, fmt.Sprintf(
				"%s:%d: external action `uses: %s` must be pinned to a 40-character lowercase commit SHA",
				relPath, idx+1, ref,
			))
		}
	}
	return violations
}

func TestWorkflowAggregateGateJobs(t *testing.T) {
	root := repoRoot(t)

	workflows := []struct {
		relPath string
		gateJob string
	}{
		{
			relPath: filepath.Join(".github", "workflows", "test.yml"),
			gateJob: "test-gate",
		},
		{
			relPath: filepath.Join(".github", "workflows", "interop-lab.yml"),
			gateJob: "interop-lab-gate",
		},
	}

	for _, wf := range workflows {
		t.Run(wf.gateJob, func(t *testing.T) {
			fullPath := filepath.Join(root, wf.relPath)
			raw, err := os.ReadFile(fullPath)
			if err != nil {
				t.Fatalf("read %s: %v", wf.relPath, err)
			}
			content := string(raw)

			allJobs := extractYAMLTopLevelJobNames(content)
			if len(allJobs) == 0 {
				t.Fatalf("%s: no jobs found", wf.relPath)
			}

			expectedNeeds := make([]string, 0, len(allJobs)-1)
			foundGate := false
			for _, job := range allJobs {
				if job == wf.gateJob {
					foundGate = true
					continue
				}
				expectedNeeds = append(expectedNeeds, job)
			}
			if !foundGate {
				t.Fatalf("%s: aggregate gate job %q not found", wf.relPath, wf.gateJob)
			}

			gateLines := extractYAMLJobLines(content, wf.gateJob)
			if len(gateLines) == 0 {
				t.Fatalf("%s: failed to extract lines for gate job %q", wf.relPath, wf.gateJob)
			}
			gateBlock := strings.Join(gateLines, "\n")

			if !hasJobScalarField(gateLines, "if", "always()") {
				t.Errorf("%s: gate job %q must set `if: always()`", wf.relPath, wf.gateJob)
			}
			if !hasJobScalarField(gateLines, "timeout-minutes", "5") {
				t.Errorf("%s: gate job %q must set `timeout-minutes: 5`", wf.relPath, wf.gateJob)
			}
			if !hasReadOnlyContentsPermission(gateLines) {
				t.Errorf("%s: gate job %q must set read-only `permissions: contents: read`", wf.relPath, wf.gateJob)
			}

			actualNeeds := extractYAMLJobNeeds(gateLines)
			if len(actualNeeds) == 0 {
				t.Fatalf("%s: gate job %q has empty `needs`", wf.relPath, wf.gateJob)
			}

			actualSet := make(map[string]bool, len(actualNeeds))
			for _, dep := range actualNeeds {
				if actualSet[dep] {
					t.Errorf("%s: gate job %q lists duplicate dependency %q in `needs`", wf.relPath, wf.gateJob, dep)
				}
				actualSet[dep] = true
			}

			expectedSet := make(map[string]bool, len(expectedNeeds))
			for _, job := range expectedNeeds {
				expectedSet[job] = true
				if !actualSet[job] {
					t.Errorf("%s: job %q is missing from %q `needs` list", wf.relPath, job, wf.gateJob)
				}
			}
			for _, dep := range actualNeeds {
				if !expectedSet[dep] {
					t.Errorf("%s: gate job %q lists unknown job %q in `needs`", wf.relPath, wf.gateJob, dep)
				}
			}

			referencedResults := make(map[string]bool)
			for _, m := range reNeedsResultExpr.FindAllStringSubmatch(gateBlock, -1) {
				referencedResults[m[1]] = true
			}
			for _, job := range expectedNeeds {
				if !referencedResults[job] {
					t.Errorf("%s: gate job %q does not check `needs.%s.result`", wf.relPath, wf.gateJob, job)
				}
			}
		})
	}
}

func TestInteropLabPullRequestHasNoPathsFilter(t *testing.T) {
	root := repoRoot(t)
	interopPath := filepath.Join(root, ".github", "workflows", "interop-lab.yml")
	raw, err := os.ReadFile(interopPath)
	if err != nil {
		t.Fatalf("read interop-lab.yml: %v", err)
	}

	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	inOn := false
	inPullRequest := false
	foundPullRequest := false
	for _, rawLine := range lines {
		line := stripYAMLComment(rawLine)
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if !inOn {
			if line == "on:" {
				inOn = true
			}
			continue
		}
		if !strings.HasPrefix(line, " ") {
			break
		}
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") {
			if strings.HasPrefix(trimmed, "pull_request:") {
				inPullRequest = true
				foundPullRequest = true
				continue
			}
			if inPullRequest {
				break
			}
			continue
		}
		if inPullRequest && strings.HasPrefix(trimmed, "paths:") {
			t.Errorf(".github/workflows/interop-lab.yml must not define `pull_request.paths` so interop-lab-gate runs on every PR")
		}
	}
	if !foundPullRequest {
		t.Fatalf(".github/workflows/interop-lab.yml: `on.pull_request` trigger not found")
	}
}

func TestWorkflowGateScriptsBehavior(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("gate jobs execute on ubuntu-latest bash")
	}

	root := repoRoot(t)

	workflows := []struct {
		relPath  string
		gateJob  string
		docsJobs map[string]string
	}{
		{
			relPath: filepath.Join(".github", "workflows", "test.yml"),
			gateJob: "test-gate",
			docsJobs: map[string]string{
				"CHANGES_RESULT":         "success",
				"DOCS_GUARDRAILS_RESULT": "success",
			},
		},
		{
			relPath: filepath.Join(".github", "workflows", "interop-lab.yml"),
			gateJob: "interop-lab-gate",
			docsJobs: map[string]string{
				"CHANGES_RESULT": "success",
			},
		},
	}

	for _, wf := range workflows {
		t.Run(wf.gateJob, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(root, wf.relPath))
			if err != nil {
				t.Fatalf("read %s: %v", wf.relPath, err)
			}
			gateLines := extractYAMLJobLines(string(raw), wf.gateJob)
			envVars := extractStepEnvVarNames(gateLines)
			script := extractStepRunScript(gateLines)
			if len(envVars) == 0 || strings.TrimSpace(script) == "" {
				t.Fatalf("%s: failed to extract env vars or run script from %q", wf.relPath, wf.gateJob)
			}

			makeEnv := func(defaultVal string, overrides map[string]string) []string {
				vals := make(map[string]string, len(envVars))
				for _, k := range envVars {
					vals[k] = defaultVal
				}
				maps.Copy(vals, overrides)
				keys := make([]string, 0, len(vals))
				for k := range vals {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				env := append([]string(nil), os.Environ()...)
				for _, k := range keys {
					env = append(env, fmt.Sprintf("%s=%s", k, vals[k]))
				}
				return env
			}

			runScript := func(env []string) (string, error) {
				cmd := exec.Command("bash", "-c", script)
				cmd.Env = env
				out, err := cmd.CombinedOutput()
				return string(out), err
			}

			if out, err := runScript(makeEnv("skipped", wf.docsJobs)); err != nil {
				t.Errorf("%s docs/frontend skip scenario failed unexpectedly: %v\n%s", wf.gateJob, err, out)
			}
			if out, err := runScript(makeEnv("success", nil)); err != nil {
				t.Errorf("%s all-success scenario failed unexpectedly: %v\n%s", wf.gateJob, err, out)
			}
			for _, badChanges := range []string{"failure", "cancelled", "skipped"} {
				if out, err := runScript(makeEnv("skipped", map[string]string{"CHANGES_RESULT": badChanges})); err == nil {
					t.Errorf("%s should fail when CHANGES_RESULT=%s, but exited 0:\n%s", wf.gateJob, badChanges, out)
				}
			}
			for _, k := range envVars {
				if k == "CHANGES_RESULT" {
					continue
				}
				for _, badResult := range []string{"failure", "cancelled"} {
					overrides := map[string]string{
						"CHANGES_RESULT": "success",
						k:                badResult,
					}
					if out, err := runScript(makeEnv("skipped", overrides)); err == nil {
						t.Errorf("%s should fail when %s=%s, but exited 0:\n%s", wf.gateJob, k, badResult, out)
					}
				}
			}
		})
	}
}

func TestGoJobDoesNotGrantActionsWrite(t *testing.T) {
	root := repoRoot(t)
	relPath := filepath.Join(".github", "workflows", "test.yml")
	raw, err := os.ReadFile(filepath.Join(root, relPath))
	if err != nil {
		t.Fatalf("read %s: %v", relPath, err)
	}
	content := string(raw)

	goLines := extractYAMLJobLines(content, "go")
	if len(goLines) == 0 {
		t.Fatalf("%s: failed to extract lines for job %q", relPath, "go")
	}
	goPerms := extractYAMLJobPermissions(goLines)
	if strings.EqualFold(goPerms["actions"], "write") {
		t.Errorf("%s: job %q must not grant `actions: write`; isolate cache pruning in a dedicated default-branch job", relPath, "go")
	}

	pruneLines := extractYAMLJobLines(content, "prune-go-build-cache")
	if len(pruneLines) == 0 {
		t.Fatalf("%s: expected dedicated job %q for Go build cache pruning", relPath, "prune-go-build-cache")
	}
	prunePerms := extractYAMLJobPermissions(pruneLines)
	if prunePerms["actions"] != "write" {
		t.Errorf("%s: job %q must grant `actions: write` (got %v)", relPath, "prune-go-build-cache", prunePerms)
	}
	pruneBlock := strings.Join(pruneLines, "\n")
	if strings.Contains(pruneBlock, "actions/checkout") {
		t.Errorf("%s: job %q must not check out repository code", relPath, "prune-go-build-cache")
	}
	if !strings.Contains(pruneBlock, "github.event_name == 'push'") ||
		!strings.Contains(pruneBlock, "refs/heads/master") ||
		!strings.Contains(pruneBlock, "refs/heads/main") {
		t.Errorf("%s: job %q must be gated to default-branch push events", relPath, "prune-go-build-cache")
	}
}

func extractYAMLJobPermissions(jobLines []string) map[string]string {
	perms := make(map[string]string)
	inPerms := false
	for _, rawLine := range jobLines {
		line := stripYAMLComment(rawLine)
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") {
			if after, ok := strings.CutPrefix(trimmed, "permissions:"); ok {
				rest := strings.TrimSpace(after)
				if rest == "" {
					inPerms = true
					continue
				}
				inPerms = false
				if strings.HasPrefix(rest, "{") && strings.HasSuffix(rest, "}") {
					inner := strings.TrimSpace(rest[1 : len(rest)-1])
					for entry := range strings.SplitSeq(inner, ",") {
						if k, v, ok := strings.Cut(entry, ":"); ok {
							perms[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
						}
					}
				}
				continue
			}
			inPerms = false
			continue
		}
		if inPerms {
			if k, v, ok := strings.Cut(trimmed, ":"); ok {
				perms[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
			}
		}
	}
	return perms
}

func extractYAMLTopLevelJobNames(content string) []string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	inJobs := false
	var jobs []string
	for _, rawLine := range lines {
		line := stripYAMLComment(rawLine)
		if !inJobs {
			if strings.TrimSpace(line) == "jobs:" && !strings.HasPrefix(line, " ") {
				inJobs = true
			}
			continue
		}
		if line != "" && !strings.HasPrefix(line, " ") {
			break
		}
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") {
			trimmed := strings.TrimSpace(line)
			if name, ok := strings.CutSuffix(trimmed, ":"); ok && name != "" {
				jobs = append(jobs, name)
			}
		}
	}
	return jobs
}

func extractYAMLJobNeeds(jobLines []string) []string {
	var needs []string
	inNeedsList := false
	for _, rawLine := range jobLines {
		line := stripYAMLComment(rawLine)
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") {
			if after, ok := strings.CutPrefix(trimmed, "needs:"); ok {
				rest := strings.TrimSpace(after)
				if rest == "" {
					inNeedsList = true
					continue
				}
				inNeedsList = false
				if strings.HasPrefix(rest, "[") && strings.HasSuffix(rest, "]") {
					inner := strings.TrimSpace(rest[1 : len(rest)-1])
					for item := range strings.SplitSeq(inner, ",") {
						if tok := strings.TrimSpace(item); tok != "" {
							needs = append(needs, tok)
						}
					}
				} else {
					needs = append(needs, rest)
				}
				continue
			}
			inNeedsList = false
			continue
		}
		if inNeedsList && strings.HasPrefix(trimmed, "- ") {
			if tok := strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")); tok != "" {
				needs = append(needs, tok)
			}
		}
	}
	return needs
}

func hasJobScalarField(jobLines []string, key, expectedVal string) bool {
	prefix := "    " + key + ":"
	for _, rawLine := range jobLines {
		line := stripYAMLComment(rawLine)
		if after, ok := strings.CutPrefix(line, prefix); ok {
			val := strings.TrimSpace(after)
			val = strings.Trim(val, `"'`)
			return val == expectedVal
		}
	}
	return false
}

func hasReadOnlyContentsPermission(jobLines []string) bool {
	inPerms := false
	hasContentsRead := false
	for _, rawLine := range jobLines {
		line := stripYAMLComment(rawLine)
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") {
			if trimmed == "permissions:" {
				inPerms = true
				continue
			}
			inPerms = false
			continue
		}
		if inPerms {
			if trimmed != "contents: read" {
				return false
			}
			hasContentsRead = true
		}
	}
	return hasContentsRead
}

func extractStepEnvVarNames(jobLines []string) []string {
	var vars []string
	inEnv := false
	envIndent := 0
	for _, rawLine := range jobLines {
		line := stripYAMLComment(rawLine)
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if !inEnv {
			if trimmed == "env:" {
				inEnv = true
				envIndent = indent
			}
			continue
		}
		if indent <= envIndent {
			break
		}
		if idx := strings.IndexByte(trimmed, ':'); idx > 0 {
			vars = append(vars, strings.TrimSpace(trimmed[:idx]))
		}
	}
	return vars
}

func extractStepRunScript(jobLines []string) string {
	var scriptLines []string
	inRun := false
	runIndent := 0
	blockIndent := -1
	for _, rawLine := range jobLines {
		trimmed := strings.TrimSpace(rawLine)
		indent := len(rawLine) - len(strings.TrimLeft(rawLine, " "))
		if !inRun {
			if trimmed == "run: |" {
				inRun = true
				runIndent = indent
			}
			continue
		}
		if trimmed == "" {
			scriptLines = append(scriptLines, "")
			continue
		}
		if indent <= runIndent {
			break
		}
		if blockIndent < 0 {
			blockIndent = indent
		}
		if len(rawLine) >= blockIndent {
			scriptLines = append(scriptLines, rawLine[blockIndent:])
		} else {
			scriptLines = append(scriptLines, trimmed)
		}
	}
	return strings.Join(scriptLines, "\n")
}

func TestPreCommitHookUsesGolangciLintFmt(t *testing.T) {
	root := repoRoot(t)
	hookPath := filepath.Join(root, ".githooks", "pre-commit")
	raw, err := os.ReadFile(hookPath)
	if err != nil {
		t.Fatalf("read .githooks/pre-commit: %v", err)
	}
	content := string(raw)

	requiredSnippets := []string{
		"command -v golangci-lint",
		"go env GOPATH",
		"go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0",
		`git show ":$go_file"`,
		"CGO_ENABLED=0",
		"fmt --config",
		".golangci.yml",
		"Fix with: just fmt",
	}
	for _, want := range requiredSnippets {
		if !strings.Contains(content, want) {
			t.Errorf(".githooks/pre-commit missing required snippet %q", want)
		}
	}

	forbiddenSnippets := []string{
		"command -v gofmt",
		"gofmt <",
		"gofmt -w",
	}
	for _, forbidden := range forbiddenSnippets {
		if strings.Contains(content, forbidden) {
			t.Errorf(".githooks/pre-commit must not contain bare gofmt snippet %q", forbidden)
		}
	}

	if runtime.GOOS == "windows" {
		t.Skip("pre-commit hook executes under bash on Unix")
	}

	setupTempRepo := func(t *testing.T) string {
		t.Helper()
		tmpRepo := t.TempDir()

		runGit := func(args ...string) {
			t.Helper()
			cmd := exec.Command("git", args...)
			cmd.Dir = tmpRepo
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v failed: %v\n%s", args, err, out)
			}
		}
		runGit("init")

		if err := os.MkdirAll(filepath.Join(tmpRepo, ".githooks"), 0o755); err != nil {
			t.Fatalf("mkdir .githooks: %v", err)
		}
		if err := os.WriteFile(filepath.Join(tmpRepo, ".githooks", "pre-commit"), raw, 0o755); err != nil {
			t.Fatalf("write pre-commit: %v", err)
		}
		golangciCfg, err := os.ReadFile(filepath.Join(root, ".golangci.yml"))
		if err != nil {
			t.Fatalf("read .golangci.yml: %v", err)
		}
		if err := os.WriteFile(filepath.Join(tmpRepo, ".golangci.yml"), golangciCfg, 0o600); err != nil {
			t.Fatalf("write .golangci.yml: %v", err)
		}
		goMod, err := os.ReadFile(filepath.Join(root, "go.mod"))
		if err != nil {
			t.Fatalf("read go.mod: %v", err)
		}
		if err := os.WriteFile(filepath.Join(tmpRepo, "go.mod"), goMod, 0o600); err != nil {
			t.Fatalf("write go.mod: %v", err)
		}
		return tmpRepo
	}

	stageFile := func(t *testing.T, repoDir, relPath, body string) {
		t.Helper()
		full := filepath.Join(repoDir, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", relPath, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", relPath, err)
		}
		cmd := exec.Command("git", "add", relPath)
		cmd.Dir = repoDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git add %s failed: %v\n%s", relPath, err, out)
		}
	}

	t.Run("missing_golangci_lint_fails_fast_with_install_hint", func(t *testing.T) {
		tmpRepo := setupTempRepo(t)
		stageFile(t, tmpRepo, "sample.go", "package sample\n")

		binDir := t.TempDir()
		for _, tool := range []string{"bash", "git", "awk", "mktemp", "cmp", "rm", "cat", "env"} {
			if resolved, err := exec.LookPath(tool); err == nil {
				if err := os.Symlink(resolved, filepath.Join(binDir, tool)); err != nil {
					t.Fatalf("symlink %s: %v", tool, err)
				}
			}
		}

		cmd := exec.Command("bash", filepath.Join(tmpRepo, ".githooks", "pre-commit"))
		cmd.Dir = tmpRepo
		cmd.Env = []string{
			"PATH=" + binDir,
			"GOPATH=" + t.TempDir(),
			"HOME=" + t.TempDir(),
		}
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("expected pre-commit to fail when golangci-lint is missing, but exited 0:\n%s", out)
		}
		if !strings.Contains(string(out), "go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0") {
			t.Errorf("expected install hint in output, got:\n%s", out)
		}
	})

	golangciBin := resolveGolangciLintBin(t)
	if golangciBin == "" {
		t.Skip("golangci-lint not installed in PATH or GOPATH/bin; skipping live hook formatting check")
	}

	runHook := func(t *testing.T, repoDir string) (string, error) {
		t.Helper()
		cmd := exec.Command("bash", filepath.Join(repoDir, ".githooks", "pre-commit"))
		cmd.Dir = repoDir
		cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(golangciBin)+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	t.Run("rejects_misordered_noone_imports", func(t *testing.T) {
		tmpRepo := setupTempRepo(t)
		// Bare gofmt accepts this file, but golangci-lint fmt (goimports with local-prefixes: [noone]) rejects it.
		misordered := `package sample

import (
	"fmt"
	"noone/internal/buildinfo"
)

func f() { fmt.Println(buildinfo.Version) }
`
		stageFile(t, tmpRepo, "sample.go", misordered)

		out, err := runHook(t, tmpRepo)
		if err == nil {
			t.Fatalf("expected pre-commit to reject misordered noone imports, but exited 0:\n%s", out)
		}
		if !strings.Contains(out, "sample.go") || !strings.Contains(out, "Fix with: just fmt") {
			t.Errorf("expected unformatted file and 'Fix with: just fmt' hint, got:\n%s", out)
		}
	})

	t.Run("rejects_invalid_go_syntax", func(t *testing.T) {
		tmpRepo := setupTempRepo(t)
		stageFile(t, tmpRepo, "broken.go", "package sample\nfunc broken( {\n")

		out, err := runHook(t, tmpRepo)
		if err == nil {
			t.Fatalf("expected pre-commit to reject invalid Go syntax, but exited 0:\n%s", out)
		}
		if !strings.Contains(out, "broken.go") {
			t.Errorf("expected broken.go in error output, got:\n%s", out)
		}
	})

	t.Run("passes_formatted_staged_file_ignoring_unstaged_edits", func(t *testing.T) {
		tmpRepo := setupTempRepo(t)
		formatted := `package sample

import (
	"fmt"

	"noone/internal/buildinfo"
)

func f() { fmt.Println(buildinfo.Version) }
`
		stageFile(t, tmpRepo, "sample.go", formatted)

		// Introduce an unstaged misordered import in the working tree; hook must inspect staged index only.
		unstaged := `package sample

import (
	"noone/internal/buildinfo"
	"fmt"
)

func f() { fmt.Println(buildinfo.Version) }
`
		if err := os.WriteFile(filepath.Join(tmpRepo, "sample.go"), []byte(unstaged), 0o600); err != nil {
			t.Fatalf("write unstaged edit: %v", err)
		}

		out, err := runHook(t, tmpRepo)
		if err != nil {
			t.Fatalf("expected pre-commit to pass for formatted staged snapshot, got %v:\n%s", err, out)
		}
	})
}

func resolveGolangciLintBin(t *testing.T) string {
	t.Helper()
	if p, err := exec.LookPath("golangci-lint"); err == nil {
		return p
	}
	if out, err := exec.Command("go", "env", "GOPATH").Output(); err == nil {
		gopath := strings.TrimSpace(string(out))
		if gopath != "" {
			candidate := filepath.Join(gopath, "bin", "golangci-lint")
			if runtime.GOOS == "windows" {
				candidate += ".exe"
			}
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

func TestReleaseVerifyCIInlineFallbackParity(t *testing.T) {
	root := repoRoot(t)
	releasePath := filepath.Join(root, ".github", "workflows", "release.yml")
	raw, err := os.ReadFile(releasePath)
	if err != nil {
		t.Fatalf("read release.yml: %v", err)
	}

	verifyLines := extractYAMLJobLines(string(raw), "verify-ci")
	if len(verifyLines) == 0 {
		t.Fatal(".github/workflows/release.yml: verify-ci job not found")
	}
	verifyBlock := strings.Join(verifyLines, "\n")

	if strings.Contains(verifyBlock, "gofmt -l") {
		t.Error("release.yml verify-ci inline fallback must not use bare `gofmt -l`; use `golangci-lint fmt --diff ./...`")
	}

	requiredSnippets := []string{
		"if: steps.ci_gate.outputs.needs_inline == 'true'",
		"uses: golangci/golangci-lint-action@",
		"version: v2.16.0",
		"args: ./...",
		"CGO_ENABLED=0 golangci-lint fmt --diff ./...",
		"args: --build-tags=interop ./tests/interop/...",
		"bash -n scripts/*.sh scripts/lib/*.sh .githooks/pre-commit",
		"python3 -m unittest discover -s scripts/tests -p 'test_*.py' -v",
		"CGO_ENABLED=0 go vet ./...",
		"pnpm --dir e2e install --frozen-lockfile",
		"pnpm --dir e2e run fmt:check",
		"pnpm --dir e2e run lint",
		"pnpm --dir e2e run typecheck",
	}
	for _, want := range requiredSnippets {
		if !strings.Contains(verifyBlock, want) {
			t.Errorf("release.yml verify-ci inline fallback missing required CI parity check %q", want)
		}
	}

	// Ensure every step after the initial ci_gate check stays gated on needs_inline == 'true'
	// so normal releases with a passing Test workflow skip all inline steps.
	stepCount := 0
	var currentStep []string
	flushStep := func() {
		if len(currentStep) == 0 {
			return
		}
		stepCount++
		if stepCount > 1 {
			stepBlock := strings.Join(currentStep, "\n")
			if !strings.Contains(stepBlock, "if: steps.ci_gate.outputs.needs_inline == 'true'") {
				t.Errorf("release.yml verify-ci inline step #%d must be gated on `if: steps.ci_gate.outputs.needs_inline == 'true'`:\n%s", stepCount, currentStep[0])
			}
		}
		currentStep = nil
	}
	for _, line := range verifyLines {
		if strings.HasPrefix(line, "      - ") {
			flushStep()
		}
		if len(currentStep) > 0 || strings.HasPrefix(line, "      - ") {
			currentStep = append(currentStep, line)
		}
	}
	flushStep()
	if stepCount < 10 {
		t.Errorf("release.yml verify-ci expected at least 10 steps (including golangci-lint steps), got %d", stepCount)
	}
}
