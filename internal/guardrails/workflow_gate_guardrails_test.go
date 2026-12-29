package guardrails

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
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
				slices.Sort(keys)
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
