package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/diag"
	"noone/internal/fsmanager"
	"noone/internal/privilege"
)

const (
	windowsLabEFSMinBuild   = 6002
	windowsLabEFSMaxBuild   = 19041
	windowsLabPrintMinBuild = 9200
	windowsLabPrintMaxBuild = 20348
	windowsLabAppxBuild2022 = 20348
	windowsLabAppxBuild2025 = 26100

	windowsLabConcurrencyCallers = 16
	windowsLabConcurrencyRounds  = 3
)

type windowsLabManifest struct {
	Version int                 `json:"version"`
	Hosts   []windowsLabHost    `json:"hosts"`
	Sites   []windowsLabSiteRef `json:"sites"`
}

type windowsLabHost struct {
	Host              string   `json:"host"`
	Hostname          string   `json:"hostname"`
	OSCaption         string   `json:"os_caption"`
	OSBuild           int      `json:"os_build"`
	IISVersion        string   `json:"iis_version"`
	PowerShellVersion string   `json:"powershell_version"`
	NetFx3State       string   `json:"netfx3_state"`
	NetFx4Version     string   `json:"netfx4_version"`
	DotNetRuntimes    []string `json:"dotnet_runtimes"`
}

type windowsLabSiteRef struct {
	ID                    string `json:"id"`
	Name                  string `json:"name"`
	Host                  string `json:"host"`
	Hostname              string `json:"hostname"`
	OSCaption             string `json:"os_caption"`
	OSBuild               int    `json:"os_build"`
	Profile               string `json:"profile"`
	Runtime               string `json:"runtime"`
	ManagedRuntimeVersion string `json:"managed_runtime_version"`
	ManagedRuntimeRequest string `json:"managed_runtime_requested"`
	HostingModel          string `json:"hosting_model"`
	AppPool               string `json:"app_pool"`
	Port                  int    `json:"port"`
	Endpoint              string `json:"endpoint"`
	BusinessURL           string `json:"business_url"`
	Ready                 bool   `json:"ready"`
}

type windowsLabReport struct {
	GeneratedAt string                      `json:"generated_at"`
	Manifest    string                      `json:"manifest"`
	Sites       []windowsLabSiteResult      `json:"sites"`
	Summary     windowsLabReportSummary     `json:"summary"`
	CrashEvents []windowsLabHostCrashResult `json:"crash_events,omitempty"`
}

type windowsLabReportSummary struct {
	SiteCount          int `json:"site_count"`
	VerifiedChainCount int `json:"verified_chain_count"`
	HostCount          int `json:"host_count"`
	BuildCount         int `json:"build_count"`
}

type windowsLabSiteResult struct {
	SiteID             string                       `json:"site_id"`
	Host               string                       `json:"host"`
	Hostname           string                       `json:"hostname"`
	OSBuild            int                          `json:"os_build"`
	Profile            string                       `json:"profile"`
	HostingModel       string                       `json:"hosting_model,omitempty"`
	ManagedRuntime     string                       `json:"managed_runtime,omitempty"`
	AppPool            string                       `json:"app_pool,omitempty"`
	Snapshot           *windowsLabSnapshotSummary   `json:"snapshot,omitempty"`
	OriginalIdentity   string                       `json:"original_identity,omitempty"`
	Candidates         []privilege.ChainCandidate   `json:"candidates,omitempty"`
	DefaultAttempt     *windowsLabElevationResult   `json:"default_attempt,omitempty"`
	ExplicitAttempts   []windowsLabElevationResult  `json:"explicit_attempts,omitempty"`
	OutOfRangeAttempts []windowsLabElevationResult  `json:"out_of_range_attempts,omitempty"`
	VerifiedChains     []string                     `json:"verified_chains,omitempty"`
	SuccessfulChain    string                       `json:"successful_chain,omitempty"`
	Concurrency        *windowsLabConcurrencyResult `json:"concurrency,omitempty"`
	Recycle            *windowsLabRecycleResult     `json:"recycle,omitempty"`
	Spooler            *windowsLabSpoolerResult     `json:"spooler,omitempty"`
	AppxService        *windowsLabAppxServiceResult `json:"appx_service,omitempty"`
}

type windowsLabSnapshotSummary struct {
	Hostname             string   `json:"hostname"`
	OSVersion            string   `json:"os_version"`
	WindowsBuild         int      `json:"windows_build"`
	Framework            string   `json:"framework"`
	SAPIOrHost           string   `json:"sapi_or_host"`
	LanguageVersion      string   `json:"language_version"`
	CLRVersion           string   `json:"clr_version"`
	IsCore               bool     `json:"is_core"`
	IsIISHosted          bool     `json:"is_iis_hosted"`
	IsAspNetCore         bool     `json:"is_aspnet_core"`
	ProcessUser          string   `json:"process_user"`
	TempDir              string   `json:"temp_dir"`
	TempWritable         bool     `json:"temp_writable"`
	TokenPrivilegesKnown bool     `json:"token_privileges_known"`
	TokenPrivileges      []string `json:"token_privileges,omitempty"`
}

type windowsLabElevationResult struct {
	Trigger            string                     `json:"trigger"`
	ChainID            string                     `json:"chain_id,omitempty"`
	Status             string                     `json:"status,omitempty"`
	ErrorCode          string                     `json:"error_code,omitempty"`
	LastErrorCode      string                     `json:"last_error_code,omitempty"`
	CapabilityID       string                     `json:"capability_id,omitempty"`
	Technique          string                     `json:"technique,omitempty"`
	BootInstanceID     string                     `json:"boot_instance_id,omitempty"`
	Attempts           []privilege.ChainAttempt   `json:"attempts,omitempty"`
	Candidates         []privilege.ChainCandidate `json:"candidates,omitempty"`
	TransportErrorCode string                     `json:"transport_error_code,omitempty"`
	TransportErrorText string                     `json:"transport_error_text,omitempty"`
	Success            bool                       `json:"success"`
	DurationMS         int64                      `json:"duration_ms"`
}

type windowsLabRecycleResult struct {
	Chain                 string `json:"chain"`
	BootInstanceIDBefore  string `json:"boot_instance_id_before"`
	StatusAfterRecycle    string `json:"status_after_recycle,omitempty"`
	LastErrorCode         string `json:"last_error_code,omitempty"`
	ExecErrorCode         string `json:"exec_error_code,omitempty"`
	UnelevatedStatus      string `json:"unelevated_status,omitempty"`
	OriginalIdentityAfter string `json:"original_identity_after,omitempty"`
}

type windowsLabSpoolerResult struct {
	SiteID          string   `json:"site_id"`
	PrintEligible   bool     `json:"print_eligible"`
	CandidateReason string   `json:"candidate_reason,omitempty"`
	ErrorCode       string   `json:"error_code,omitempty"`
	AttemptCodes    []string `json:"attempt_codes,omitempty"`
	Restored        bool     `json:"restored"`
}

type windowsLabAppxServiceResult struct {
	SiteID          string   `json:"site_id"`
	AppxEligible    bool     `json:"appx_eligible"`
	InitialState    string   `json:"initial_state,omitempty"`
	FinalState      string   `json:"final_state,omitempty"`
	CandidateReason string   `json:"candidate_reason,omitempty"`
	ErrorCode       string   `json:"error_code,omitempty"`
	AttemptCodes    []string `json:"attempt_codes,omitempty"`
	Restored        bool     `json:"restored"`
}

type windowsLabCrashEvent struct {
	RecordID    uint64 `json:"record_id"`
	TimeCreated string `json:"time_created"`
	Provider    string `json:"provider"`
	EventID     int    `json:"event_id"`
	Message     string `json:"message"`
}

type windowsLabHostCrashResult struct {
	Host   string                 `json:"host"`
	Since  string                 `json:"since"`
	Error  string                 `json:"error,omitempty"`
	Events []windowsLabCrashEvent `json:"events"`
}

type windowsLabConcurrencyResult struct {
	ChainID              string `json:"chain_id"`
	ParallelCalls        int    `json:"parallel_calls"`
	Rounds               int    `json:"rounds"`
	SuccessCount         int    `json:"success_count"`
	ConflictCount        int    `json:"conflict_count"`
	AlreadyElevatedCount int    `json:"already_elevated_count"`
}

type windowsLabElevationCall struct {
	response *privilege.ElevateResponse
	err      error
}

type windowsLabControlResult struct {
	OK          bool                   `json:"ok"`
	Action      string                 `json:"action"`
	Site        string                 `json:"site"`
	AppPool     string                 `json:"app_pool"`
	Spooler     string                 `json:"spooler"`
	AppxService string                 `json:"appx_service,omitempty"`
	Since       string                 `json:"since,omitempty"`
	CrashEvents []windowsLabCrashEvent `json:"crash_events,omitempty"`
}

func TestWindowsIISPrivilegeIntegration(t *testing.T) {
	manifestPath := strings.TrimSpace(os.Getenv("NOONE_WINDOWS_LAB_MANIFEST"))
	if manifestPath == "" {
		t.Skip("NOONE_WINDOWS_LAB_MANIFEST is not set")
	}
	manifest := readWindowsLabManifest(t, manifestPath)
	if len(manifest.Sites) == 0 {
		t.Fatalf("Windows lab manifest contains no ready sites: %s", manifestPath)
	}
	startedAt := time.Now().UTC()
	repoRoot := findWindowsLabRepoRoot(t)
	resultsPath := filepath.Join(repoRoot, "build", "windows-lab", "privilege-results.json")
	if override := strings.TrimSpace(os.Getenv("NOONE_WINDOWS_LAB_RESULTS")); override != "" {
		resultsPath = override
		if !filepath.IsAbs(resultsPath) {
			resultsPath = filepath.Join(repoRoot, resultsPath)
		}
	}
	results := make([]windowsLabSiteResult, len(manifest.Sites))
	var crashResults []windowsLabHostCrashResult
	for i := range manifest.Sites {
		site := manifest.Sites[i]
		results[i] = windowsLabSiteResult{
			SiteID:         site.ID,
			Host:           site.Host,
			Hostname:       site.Hostname,
			OSBuild:        site.OSBuild,
			Profile:        site.Profile,
			HostingModel:   site.HostingModel,
			ManagedRuntime: site.ManagedRuntimeVersion,
			AppPool:        site.AppPool,
		}
	}
	defer func() {
		report := buildWindowsLabReport(manifestPath, manifest, results, crashResults)
		if err := writeWindowsLabReport(resultsPath, report); err != nil {
			t.Errorf("write Windows lab privilege report: %v", err)
			return
		}
		t.Logf("Windows lab privilege report: %s", resultsPath)
	}()

	spoolerSite := selectWindowsLabSpoolerSite(manifest.Sites)
	appxServiceSite := selectWindowsLabAppxServiceSite(manifest.Sites)
	concurrencySite := selectWindowsLabConcurrencySite(manifest.Sites)
	restoreAppxServices := prepareWindowsLabAppxServices(t, repoRoot, manifest)
	for i := range manifest.Sites {
		site := manifest.Sites[i]
		name := fmt.Sprintf("%s/%s", site.Host, site.Name)
		t.Run(name, func(t *testing.T) {
			runWindowsLabSite(
				t,
				repoRoot,
				site,
				&results[i],
				spoolerSite[site.Host] == site.ID,
				appxServiceSite[site.Host] == site.ID,
				concurrencySite[site.Host] == site.ID,
			)
		})
	}
	restoreAppxServices()

	verifiedChains := 0
	for i := range results {
		if len(results[i].VerifiedChains) > 0 {
			verifiedChains++
		}
	}
	if verifiedChains == 0 {
		t.Errorf("no Windows privilege chain reached a verified SYSTEM command; inspect %s", resultsPath)
	}
	verifyWindowsLabManifestCoverage(t, manifest)
	crashResults = verifyWindowsLabCrashEvents(t, repoRoot, manifest, startedAt)
}

func runWindowsLabSite(t *testing.T, repoRoot string, site windowsLabSiteRef, result *windowsLabSiteResult, runSpooler, runAppxService, runConcurrency bool) {
	t.Helper()
	ctx := context.Background()
	env := newTestEnv(t)
	created, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     fmt.Sprintf("Windows lab %s %s", site.Host, site.Name),
		Runtime:  "dotnet",
		Endpoint: "",
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = env.svc.UnelevateSite(cleanupCtx, app.AdminActor(), created.ID)
	})

	generated, err := env.svc.GenerateScriptWithRequest(ctx, app.AdminActor(), created.ID, app.GenerateScriptRequest{
		Runtime: "dotnet",
		Profile: site.Profile,
	})
	if err != nil {
		t.Fatalf("generate %s script: %v", site.Profile, err)
	}
	artifactPath := deployWindowsLabArtifact(t, repoRoot, site, generated.Filename, generated.Content)
	runWindowsLabCLI(t, repoRoot, "deploy", "--target", site.ID, "--file", artifactPath)

	endpoint := strings.TrimSpace(site.Endpoint)
	if endpoint == "" {
		t.Fatalf("manifest site %s has no NNEP endpoint", site.ID)
	}
	if _, err := env.svc.UpdateSite(ctx, created.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("update site endpoint to %s: %v", endpoint, err)
	}

	connectCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	connected, err := env.svc.ConnectSite(connectCtx, app.AdminActor(), created.ID)
	cancel()
	if err != nil {
		t.Fatalf("connect site %s: %v", site.ID, err)
	}
	if connected.AutoCollectErr != "" {
		t.Fatalf("initial diagnostic collection failed with %s", connected.AutoCollectErr)
	}
	if connected.InitialSnapshot == nil {
		t.Fatalf("connect did not collect an initial diagnostic snapshot")
	}
	snapshot := parseWindowsLabSnapshot(t, connected.InitialSnapshot.BodyJSON)
	summary := buildWindowsLabSnapshotSummary(snapshot)
	result.Snapshot = &summary
	verifyWindowsLabSnapshot(t, site, snapshot, &summary)

	defaultResponse := execWindowsLabCommand(t, ctx, env, created.ID, "whoami", "")
	originalIdentity := strings.TrimSpace(defaultResponse.Stdout)
	result.OriginalIdentity = originalIdentity
	verifyWindowsLabSnapshotProcessUser(t, summary.ProcessUser, site.AppPool)
	verifyWindowsLabAppPoolIdentity(t, "original command", originalIdentity, site.AppPool)
	if !strings.EqualFold(windowsLabIdentityAccount(summary.ProcessUser), windowsLabIdentityAccount(originalIdentity)) {
		t.Errorf("diagnostic process user = %q, original whoami = %q, want equal identities", summary.ProcessUser, originalIdentity)
	}
	verifyWindowsLabCommandMetadata(t, defaultResponse, privilege.IdentityOriginal, privilege.IdentityOriginal, false, "", "native")

	originalResponse := execWindowsLabCommand(t, ctx, env, created.ID, "whoami", privilege.IdentityOriginal)
	verifyWindowsLabCommandMetadata(t, originalResponse, privilege.IdentityOriginal, privilege.IdentityOriginal, false, "", "native")
	if strings.TrimSpace(originalResponse.Stdout) != originalIdentity {
		t.Errorf("original identity changed before elevation: got %q, want %q", strings.TrimSpace(originalResponse.Stdout), originalIdentity)
	}
	_, err = execWindowsLabCommandResult(ctx, env, created.ID, "whoami", privilege.IdentityElevated)
	if code := windowsLabErrorCode(err); code != privilege.CodeElevationRequired {
		t.Errorf("pre-elevation elevated command error code = %q, want %q (err=%v)", code, privilege.CodeElevationRequired, err)
	}
	verifyWindowsLabInternalPluginIsolation(t, ctx, env, created.ID)
	verifyWindowsLabDesktopScreenshot(t, ctx, env, created.ID)

	privilegeView, err := env.svc.GetSitePrivilege(ctx, app.AdminActor(), created.ID)
	if err != nil {
		t.Fatalf("get initial privilege status: %v", err)
	}
	result.Candidates = privilegeView.Candidates
	verifyWindowsLabInitialPrivilege(t, site.OSBuild, privilegeView)
	verifyWindowsLabInvalidChainRejection(t, ctx, env, created.ID)

	defaultAttempt := attemptWindowsLabElevation(t, ctx, env, created.ID, "default", "", privilege.ElevateRequest{})
	result.DefaultAttempt = &defaultAttempt
	supportedChains := windowsLabChainIDsForBuild(site.OSBuild)
	if len(supportedChains) == 0 {
		verifyWindowsLabNoEligibleElevation(t, defaultAttempt)
	}
	elevatedChecksDone := false
	if defaultAttempt.Success {
		successful := verifyWindowsLabElevatedState(t, ctx, env, created.ID, originalIdentity, defaultAttempt, "default")
		if successful {
			result.VerifiedChains = append(result.VerifiedChains, "default")
			if result.SuccessfulChain == "" {
				result.SuccessfulChain = firstWindowsLabAttemptChain(defaultAttempt)
			}
			runWindowsLabElevatedChecks(t, ctx, env, created.ID)
			elevatedChecksDone = true
		}
	}
	cleanupWindowsLabElevation(t, ctx, env, created.ID)

	for _, chainID := range supportedChains {
		attempt := attemptWindowsLabElevation(t, ctx, env, created.ID, "explicit", chainID, privilege.ElevateRequest{
			Chains: []string{chainID},
		})
		result.ExplicitAttempts = append(result.ExplicitAttempts, attempt)
		if chainID == assets.PrivChainAppx {
			verifyWindowsLabAppxAttempt(t, site.OSBuild, attempt)
		}
		if attempt.Success {
			successful := verifyWindowsLabElevatedState(t, ctx, env, created.ID, originalIdentity, attempt, chainID)
			if successful {
				result.VerifiedChains = append(result.VerifiedChains, chainID)
				if result.SuccessfulChain == "" {
					result.SuccessfulChain = chainID
				}
				if !elevatedChecksDone {
					runWindowsLabElevatedChecks(t, ctx, env, created.ID)
					elevatedChecksDone = true
				}
			}
		}
		cleanupWindowsLabElevation(t, ctx, env, created.ID)
	}

	for _, chainID := range windowsLabOutOfRangeChainIDsForBuild(site.OSBuild) {
		attempt := attemptWindowsLabElevation(t, ctx, env, created.ID, "out-of-range", chainID, privilege.ElevateRequest{
			Chains: []string{chainID},
		})
		result.OutOfRangeAttempts = append(result.OutOfRangeAttempts, attempt)
		verifyWindowsLabOutOfRangeAttempt(t, attempt, chainID)
	}

	if runConcurrency {
		chainID := windowsLabConcurrencyChainForBuild(site.OSBuild)
		if chainID == "" {
			t.Fatalf("Windows build %d has no chain for concurrency verification", site.OSBuild)
		}
		result.Concurrency = runWindowsLabWorkerBusy(t, ctx, env, created.ID, chainID)
	}

	result.Recycle = runWindowsLabRecycle(t, ctx, repoRoot, env, created.ID, site, originalIdentity, result.SuccessfulChain)
	if runSpooler {
		result.Spooler = runWindowsLabSpooler(t, ctx, repoRoot, env, created.ID, site)
	}
	if runAppxService {
		result.AppxService = runWindowsLabAppxService(t, ctx, repoRoot, env, created.ID, site)
	}
}

func readWindowsLabManifest(t *testing.T, path string) windowsLabManifest {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read Windows lab manifest: %v", err)
	}
	var manifest windowsLabManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse Windows lab manifest: %v", err)
	}
	return manifest
}

func findWindowsLabRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("repository root containing go.mod was not found")
		}
		dir = parent
	}
}

func deployWindowsLabArtifact(t *testing.T, repoRoot string, site windowsLabSiteRef, filename, content string) string {
	t.Helper()
	sourcePath := filepath.Join(t.TempDir(), filename)
	if err := os.WriteFile(sourcePath, []byte(content), 0o600); err != nil {
		t.Fatalf("write generated %s: %v", filename, err)
	}
	if site.Profile == "iis-ashx" {
		return sourcePath
	}
	if site.Profile != "aspnet-core" {
		t.Fatalf("unsupported Windows lab profile %q", site.Profile)
	}
	return buildWindowsLabMiddleware(t, repoRoot, sourcePath)
}

func buildWindowsLabMiddleware(t *testing.T, repoRoot, sourcePath string) string {
	t.Helper()
	workDir := t.TempDir()
	outputDir := filepath.Join(workDir, "bin")
	objDir := filepath.Join(workDir, "obj") + string(os.PathSeparator)
	project := filepath.Join(repoRoot, "tests", "integration", "testdata", "windows_iis_host", "Middleware.csproj")
	command := exec.Command(
		"dotnet",
		"build",
		project,
		"-c",
		"Release",
		"-o",
		outputDir,
		"--nologo",
		"-p:AssemblyName=NoOneMiddleware",
		"-p:MiddlewareSource="+sourcePath,
		"-p:BaseIntermediateOutputPath="+objDir,
	)
	command.Dir = repoRoot
	command.Env = append(os.Environ(), "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1", "MSBUILDDISABLENODEREUSE=1")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("build ASP.NET Core middleware: %v\n%s", err, output)
	}
	dllPath := filepath.Join(outputDir, "NoOneMiddleware.dll")
	if _, err := os.Stat(dllPath); err != nil {
		t.Fatalf("built middleware is missing: %v", err)
	}
	return dllPath
}

func runWindowsLabCLI(t *testing.T, repoRoot string, args ...string) string {
	t.Helper()
	output, err := runWindowsLabCLIResult(repoRoot, args...)
	if err != nil {
		t.Fatalf("windows lab command %q failed: %v\n%s", strings.Join(args, " "), err, output)
	}
	return output
}

func runWindowsLabCLIResult(repoRoot string, args ...string) (string, error) {
	script := filepath.Join(repoRoot, "scripts", "windows-lab", "lab.py")
	commandArgs := append([]string{script}, args...)
	command := exec.Command("python3", commandArgs...)
	command.Dir = repoRoot
	command.Env = os.Environ()
	output, err := command.CombinedOutput()
	return string(output), err
}

func runWindowsLabControl(t *testing.T, repoRoot, target, host, action string, extra ...string) windowsLabControlResult {
	t.Helper()
	result, output, err := runWindowsLabControlResult(repoRoot, target, host, action, extra...)
	if err != nil {
		t.Fatalf("lab control %s failed: %v\n%s", action, err, output)
	}
	return result
}

func runWindowsLabControlResult(repoRoot, target, host, action string, extra ...string) (windowsLabControlResult, string, error) {
	args := []string{"control", "--action", action}
	if target != "" {
		args = append(args, "--target", target)
	}
	if host != "" {
		args = append(args, "--host", host)
	}
	args = append(args, extra...)
	output, err := runWindowsLabCLIResult(repoRoot, args...)
	if err != nil {
		return windowsLabControlResult{}, output, err
	}
	var result windowsLabControlResult
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		return windowsLabControlResult{}, output, fmt.Errorf("parse lab control result for %s: %w", action, err)
	}
	if !result.OK {
		return result, output, fmt.Errorf("lab control %s returned ok=false", action)
	}
	return result, output, nil
}

func parseWindowsLabSnapshot(t *testing.T, body string) *diag.SysInfoSnapshot {
	t.Helper()
	var snapshot diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(body), &snapshot); err != nil {
		t.Fatalf("parse diag.sys_info snapshot: %v", err)
	}
	return &snapshot
}

func buildWindowsLabSnapshotSummary(snapshot *diag.SysInfoSnapshot) windowsLabSnapshotSummary {
	summary := windowsLabSnapshotSummary{
		Hostname:        snapshot.Host.Hostname,
		WindowsBuild:    windowsLabWindowsBuild(snapshot),
		Framework:       snapshot.Runtime.Framework,
		SAPIOrHost:      snapshot.Runtime.SAPIOrHost,
		LanguageVersion: snapshot.Runtime.LanguageVersion,
	}
	if snapshot.Host.OSVersion != nil {
		summary.OSVersion = *snapshot.Host.OSVersion
	}
	if snapshot.Runtime.Details != nil && snapshot.Runtime.Details.DotNet != nil {
		details := snapshot.Runtime.Details.DotNet
		summary.CLRVersion = details.CLRVersion
		summary.IsCore = details.IsCore
		summary.IsIISHosted = details.IsIISHosted
		summary.IsAspNetCore = details.IsAspNetCore
	}
	if snapshot.Process != nil && snapshot.Process.User != nil {
		summary.ProcessUser = *snapshot.Process.User
	}
	if snapshot.Filesystem != nil {
		if snapshot.Filesystem.TempDir != nil {
			summary.TempDir = *snapshot.Filesystem.TempDir
		}
		if snapshot.Filesystem.TempWritable != nil {
			summary.TempWritable = *snapshot.Filesystem.TempWritable
		}
	}
	if snapshot.SecurityContext != nil {
		summary.TokenPrivilegesKnown = snapshot.SecurityContext.TokenPrivilegesKnown
		summary.TokenPrivileges = append([]string(nil), snapshot.SecurityContext.TokenPrivileges...)
	}
	return summary
}

func windowsLabWindowsBuild(snapshot *diag.SysInfoSnapshot) int {
	if snapshot == nil {
		return 0
	}
	values := make([]string, 0, 2)
	if snapshot.Host.KernelVersion != nil {
		values = append(values, *snapshot.Host.KernelVersion)
	}
	if snapshot.Host.OSVersion != nil {
		values = append(values, *snapshot.Host.OSVersion)
	}
	for _, raw := range values {
		fields := strings.FieldsFunc(strings.TrimSpace(raw), func(r rune) bool {
			return r < '0' || r > '9'
		})
		numbers := make([]int, 0, len(fields))
		for _, field := range fields {
			value, err := strconv.Atoi(field)
			if err == nil {
				numbers = append(numbers, value)
			}
		}
		if len(numbers) == 1 {
			return numbers[0]
		}
		if len(numbers) >= 3 {
			return numbers[2]
		}
	}
	return 0
}

func verifyWindowsLabSnapshot(t *testing.T, site windowsLabSiteRef, snapshot *diag.SysInfoSnapshot, summary *windowsLabSnapshotSummary) {
	t.Helper()
	if summary.WindowsBuild != site.OSBuild {
		t.Errorf("diagnostic Windows build = %d, want manifest build %d", summary.WindowsBuild, site.OSBuild)
	}
	if site.Hostname != "" && !strings.EqualFold(strings.TrimSpace(summary.Hostname), strings.TrimSpace(site.Hostname)) {
		t.Errorf("diagnostic hostname = %q, want %q", summary.Hostname, site.Hostname)
	}
	if summary.Framework != "aspnet" && summary.Framework != "aspnet-core" {
		t.Errorf("diagnostic framework = %q, want aspnet or aspnet-core", summary.Framework)
	}
	if summary.ProcessUser == "" {
		t.Errorf("diagnostic process user is empty")
	}
	if windowsLabPrivilegedIdentity(summary.ProcessUser) {
		t.Errorf("diagnostic process user %q is SYSTEM or an administrator", summary.ProcessUser)
	}
	if snapshot.SecurityContext == nil || !snapshot.SecurityContext.TokenPrivilegesKnown {
		t.Errorf("diagnostic token privileges were not collected")
	} else if !windowsLabHasTokenPrivilege(snapshot.SecurityContext.TokenPrivileges, "SeImpersonatePrivilege") {
		t.Errorf("diagnostic token privileges do not contain SeImpersonatePrivilege: %v", snapshot.SecurityContext.TokenPrivileges)
	}
	if snapshot.Filesystem == nil || snapshot.Filesystem.TempWritable == nil || !*snapshot.Filesystem.TempWritable {
		t.Errorf("diagnostic temporary directory is not writable")
	}
	if snapshot.Filesystem == nil || snapshot.Filesystem.TempDir == nil || strings.TrimSpace(*snapshot.Filesystem.TempDir) == "" {
		t.Errorf("diagnostic temporary directory is empty")
	}
	if snapshot.Runtime.Details == nil || snapshot.Runtime.Details.DotNet == nil {
		t.Errorf("diagnostic snapshot does not contain dotnet runtime details")
		return
	}
	details := snapshot.Runtime.Details.DotNet
	switch site.Profile {
	case "iis-ashx":
		if summary.Framework != "aspnet" || summary.SAPIOrHost != "iis-aspnet" {
			t.Errorf("IIS ASHX framework/sapi = %q/%q, want aspnet/iis-aspnet", summary.Framework, summary.SAPIOrHost)
		}
		if details.IsCore || !details.IsIISHosted || details.IsAspNetCore {
			t.Errorf("IIS ASHX dotnet flags = core:%t iis:%t aspnet-core:%t, want false/true/false", details.IsCore, details.IsIISHosted, details.IsAspNetCore)
		}
		major := "4"
		if strings.HasPrefix(strings.ToLower(site.ManagedRuntimeVersion), "v2") {
			major = "2"
		}
		if !strings.HasPrefix(details.CLRVersion, major+".") {
			t.Errorf("IIS ASHX CLR version = %q, want major %s for %s", details.CLRVersion, major, site.ManagedRuntimeVersion)
		}
	case "aspnet-core":
		if summary.Framework != "aspnet-core" || summary.SAPIOrHost != "aspnet-core" {
			t.Errorf("ASP.NET Core framework/sapi = %q/%q, want aspnet-core/aspnet-core", summary.Framework, summary.SAPIOrHost)
		}
		if !details.IsCore || !details.IsAspNetCore {
			t.Errorf("ASP.NET Core dotnet flags = core:%t aspnet-core:%t, want true/true", details.IsCore, details.IsAspNetCore)
		}
	default:
		t.Errorf("unsupported manifest profile %q", site.Profile)
	}
}

func windowsLabPrivilegedIdentity(identity string) bool {
	normalized := strings.ToLower(strings.TrimSpace(identity))
	return normalized == "system" ||
		normalized == "nt authority\\system" ||
		strings.HasSuffix(normalized, "\\system")
}

func windowsLabHasTokenPrivilege(privileges []string, required string) bool {
	for _, name := range privileges {
		if strings.EqualFold(strings.TrimSpace(name), required) {
			return true
		}
	}
	return false
}

func execWindowsLabCommand(t *testing.T, ctx context.Context, env *testEnv, siteID, command, identity string) *cmdexec.ExecResponse {
	t.Helper()
	response, err := execWindowsLabCommandResult(ctx, env, siteID, command, identity)
	if err != nil {
		t.Fatalf("execute %q as %s: %v", command, identity, err)
	}
	if response.ExitCode != 0 {
		t.Fatalf("execute %q as %s exited %d: stdout=%q stderr=%q", command, identity, response.ExitCode, response.Stdout, response.Stderr)
	}
	return response
}

func execWindowsLabCommandResult(ctx context.Context, env *testEnv, siteID, command, identity string) (*cmdexec.ExecResponse, error) {
	callCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	return env.svc.ExecCommand(callCtx, app.AdminActor(), siteID, cmdexec.ExecRequest{
		Cmd:       command,
		Identity:  identity,
		TimeoutMS: 15000,
	})
}

func verifyWindowsLabCommandMetadata(t *testing.T, response *cmdexec.ExecResponse, requested, effective string, elevated bool, scope, executor string) {
	t.Helper()
	if response == nil || response.Privilege == nil {
		t.Errorf("command response is missing privilege metadata")
		return
	}
	metadata := response.Privilege
	if metadata.RequestedIdentity != requested {
		t.Errorf("privilege requested_identity = %q, want %q", metadata.RequestedIdentity, requested)
	}
	if metadata.EffectiveIdentity != effective {
		t.Errorf("privilege effective_identity = %q, want %q", metadata.EffectiveIdentity, effective)
	}
	if metadata.Elevated != elevated {
		t.Errorf("privilege elevated = %t, want %t", metadata.Elevated, elevated)
	}
	if metadata.Scope != scope {
		t.Errorf("privilege scope = %q, want %q", metadata.Scope, scope)
	}
	if metadata.ExecutorKind != executor {
		t.Errorf("privilege executor_kind = %q, want %q", metadata.ExecutorKind, executor)
	}
}

func verifyWindowsLabAppPoolIdentity(t *testing.T, label, actual, appPool string) {
	t.Helper()
	if appPool == "" {
		t.Fatalf("%s: manifest app_pool is empty", label)
	}
	want := "iis apppool\\" + appPool
	if !strings.EqualFold(strings.TrimSpace(actual), want) {
		t.Errorf("%s identity = %q, want %q", label, strings.TrimSpace(actual), want)
	}
}

func verifyWindowsLabSnapshotProcessUser(t *testing.T, actual, appPool string) {
	t.Helper()
	if appPool == "" {
		t.Fatalf("diagnostic snapshot process user: manifest app_pool is empty")
	}
	full := "iis apppool\\" + appPool
	trimmed := strings.TrimSpace(actual)
	if strings.EqualFold(trimmed, full) || strings.EqualFold(trimmed, appPool) {
		return
	}
	t.Errorf("diagnostic snapshot process user = %q, want %q or %q", trimmed, full, appPool)
}

func windowsLabIdentityAccount(identity string) string {
	trimmed := strings.TrimSpace(identity)
	if _, after, ok := strings.CutLast(trimmed, "\\"); ok {
		return after
	}
	return trimmed
}

func verifyWindowsLabInitialPrivilege(t *testing.T, build int, view *privilege.PrivilegeView) {
	t.Helper()
	if view.Status != privilege.StatusNone {
		t.Errorf("initial privilege status = %q, want %q", view.Status, privilege.StatusNone)
	}
	efs, efsOK := findWindowsLabCandidate(view.Candidates, assets.PrivChainEfs)
	if !efsOK {
		t.Errorf("initial candidate list is missing %s", assets.PrivChainEfs)
	} else {
		verifyWindowsLabCandidateRange(t, efs, windowsLabEFSMinBuild, windowsLabEFSMaxBuild)
		wantEligible := windowsLabBuildInRange(build, windowsLabEFSMinBuild, windowsLabEFSMaxBuild)
		verifyWindowsLabCandidate(t, efs, wantEligible, "windows_build_out_of_range")
	}
	printChain, printOK := findWindowsLabCandidate(view.Candidates, assets.PrivChainPrint)
	if !printOK {
		t.Errorf("initial candidate list is missing %s", assets.PrivChainPrint)
	} else {
		verifyWindowsLabCandidateRange(t, printChain, windowsLabPrintMinBuild, windowsLabPrintMaxBuild)
		wantEligible := windowsLabBuildInRange(build, windowsLabPrintMinBuild, windowsLabPrintMaxBuild)
		verifyWindowsLabCandidate(t, printChain, wantEligible, "windows_build_out_of_range")
	}
	appx, appxOK := findWindowsLabCandidate(view.Candidates, assets.PrivChainAppx)
	if !appxOK {
		t.Errorf("initial candidate list is missing %s", assets.PrivChainAppx)
	} else {
		verifyWindowsLabCandidate(t, appx, true, "")
		if !appx.RuntimeBuildDiscovery {
			t.Errorf("%s runtime build discovery is disabled", appx.ChainID)
		}
		if appx.MinBuild != 0 || appx.MaxBuild != 0 || len(appx.SupportedBuilds) != 0 {
			t.Errorf("%s static build metadata = %d-%d/%v, want runtime discovery", appx.ChainID, appx.MinBuild, appx.MaxBuild, appx.SupportedBuilds)
		}
	}
}

func findWindowsLabCandidate(candidates []privilege.ChainCandidate, chainID string) (privilege.ChainCandidate, bool) {
	for _, candidate := range candidates {
		if candidate.ChainID == chainID {
			return candidate, true
		}
	}
	return privilege.ChainCandidate{}, false
}

func verifyWindowsLabCandidate(t *testing.T, candidate privilege.ChainCandidate, wantEligible bool, wantReason string) {
	t.Helper()
	if candidate.Eligible != wantEligible {
		t.Errorf("%s eligible = %t, want %t (reason=%q)", candidate.ChainID, candidate.Eligible, wantEligible, candidate.Reason)
	}
	if !wantEligible && candidate.Reason != wantReason {
		t.Errorf("%s reason = %q, want %q", candidate.ChainID, candidate.Reason, wantReason)
	}
}

func verifyWindowsLabCandidateRange(t *testing.T, candidate privilege.ChainCandidate, minBuild, maxBuild int) {
	t.Helper()
	if candidate.MinBuild != minBuild || candidate.MaxBuild != maxBuild {
		t.Errorf("%s build range = %d-%d, want %d-%d", candidate.ChainID, candidate.MinBuild, candidate.MaxBuild, minBuild, maxBuild)
	}
}

func windowsLabBuildInRange(build, minBuild, maxBuild int) bool {
	return build >= minBuild && build <= maxBuild
}

func windowsLabChainIDsForBuild(build int) []string {
	chains := make([]string, 0, 3)
	if windowsLabBuildInRange(build, windowsLabEFSMinBuild, windowsLabEFSMaxBuild) {
		chains = append(chains, assets.PrivChainEfs)
	}
	if windowsLabBuildInRange(build, windowsLabPrintMinBuild, windowsLabPrintMaxBuild) {
		chains = append(chains, assets.PrivChainPrint)
	}
	chains = append(chains, assets.PrivChainAppx)
	return chains
}

func windowsLabOutOfRangeChainIDsForBuild(build int) []string {
	chains := make([]string, 0, 2)
	supported := windowsLabChainIDsForBuild(build)
	for _, chainID := range []string{assets.PrivChainEfs, assets.PrivChainPrint} {
		if !slices.Contains(supported, chainID) {
			chains = append(chains, chainID)
		}
	}
	return chains
}

func windowsLabConcurrencyChainForBuild(build int) string {
	if windowsLabBuildInRange(build, windowsLabPrintMinBuild, windowsLabPrintMaxBuild) {
		return assets.PrivChainPrint
	}
	if windowsLabBuildInRange(build, windowsLabEFSMinBuild, windowsLabEFSMaxBuild) {
		return assets.PrivChainEfs
	}
	return assets.PrivChainAppx
}

func attemptWindowsLabElevation(t *testing.T, ctx context.Context, env *testEnv, siteID, trigger, chainID string, request privilege.ElevateRequest) windowsLabElevationResult {
	t.Helper()
	result := windowsLabElevationResult{
		Trigger: trigger,
		ChainID: chainID,
	}
	started := time.Now()
	callCtx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	response, err := env.svc.ElevateSite(callCtx, app.AdminActor(), siteID, request)
	result.DurationMS = time.Since(started).Milliseconds()
	if err != nil {
		result.TransportErrorCode = windowsLabErrorCode(err)
		result.TransportErrorText = err.Error()
		return result
	}
	if response == nil {
		result.TransportErrorCode = "empty_response"
		result.TransportErrorText = "ElevateSite returned nil response"
		return result
	}
	result.Status = response.Status
	result.ErrorCode = response.ErrorCode
	result.LastErrorCode = response.LastErrorCode
	result.CapabilityID = response.CapabilityID
	result.Technique = response.Technique
	result.BootInstanceID = response.BootInstanceID
	result.Attempts = append([]privilege.ChainAttempt(nil), response.Attempts...)
	result.Candidates = append([]privilege.ChainCandidate(nil), response.Candidates...)
	result.Success = response.Status == privilege.StatusElevated
	if !result.Success && response.Status != privilege.StatusNone && response.Status != privilege.StatusExpired {
		t.Errorf("elevation %s returned unexpected status %q", logWindowsLabAttemptLabel(trigger, chainID), response.Status)
	}
	return result
}

func logWindowsLabAttemptLabel(trigger, chainID string) string {
	if chainID == "" {
		return trigger
	}
	return trigger + "/" + chainID
}

func verifyWindowsLabInvalidChainRejection(t *testing.T, ctx context.Context, env *testEnv, siteID string) {
	t.Helper()
	for _, chains := range [][]string{{"priv.chain.invalid"}, {""}} {
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err := env.svc.ElevateSite(callCtx, app.AdminActor(), siteID, privilege.ElevateRequest{Chains: chains})
		cancel()
		if code := windowsLabErrorCode(err); code != "invalid_input" {
			t.Errorf("ElevateSite(invalid chains %v) error code = %q, want %q (err=%v)", chains, code, "invalid_input", err)
		}
	}
	view, err := env.svc.GetSitePrivilege(ctx, app.AdminActor(), siteID)
	if err != nil {
		t.Errorf("get privilege status after invalid chain rejection: %v", err)
		return
	}
	if view.Status != privilege.StatusNone {
		t.Errorf("privilege status after invalid chain rejection = %q, want %q", view.Status, privilege.StatusNone)
	}
}

func verifyWindowsLabNoEligibleElevation(t *testing.T, attempt windowsLabElevationResult) {
	t.Helper()
	if attempt.Status != privilege.StatusNone {
		t.Errorf("no-chain elevation status = %q, want %q", attempt.Status, privilege.StatusNone)
	}
	if attempt.ErrorCode != privilege.CodeAllChainsFailed {
		t.Errorf("no-chain elevation error code = %q, want %q", attempt.ErrorCode, privilege.CodeAllChainsFailed)
	}
	if attempt.LastErrorCode != privilege.CodeAllChainsFailed {
		t.Errorf("no-chain elevation last_error_code = %q, want %q", attempt.LastErrorCode, privilege.CodeAllChainsFailed)
	}
	if len(attempt.Attempts) != 0 {
		t.Errorf("no-chain elevation returned %d chain attempts, want 0", len(attempt.Attempts))
	}
	for _, candidate := range attempt.Candidates {
		if candidate.Eligible {
			t.Errorf("no-chain elevation candidate %s is eligible (reason=%q)", candidate.ChainID, candidate.Reason)
		}
	}
}

func verifyWindowsLabAppxAttempt(t *testing.T, build int, attempt windowsLabElevationResult) {
	t.Helper()
	if attempt.TransportErrorCode != "" {
		t.Errorf("AppX elevation transport error = %q (%s)", attempt.TransportErrorCode, attempt.TransportErrorText)
	}
	supported, known := windowsLabAppxMetadataSupported(build)
	if known && supported {
		if !attempt.Success {
			t.Errorf("AppX elevation on Windows build %d did not reach SYSTEM: status=%q error_code=%q error=%q", build, attempt.Status, attempt.ErrorCode, attempt.TransportErrorText)
			verifyWindowsLabAppxAttemptRecord(t, attempt, "failed", "")
			return
		}
		if attempt.Status != privilege.StatusElevated {
			t.Errorf("AppX elevation on Windows build %d status = %q, want %q", build, attempt.Status, privilege.StatusElevated)
		}
		if attempt.ErrorCode != "" || attempt.LastErrorCode != "" {
			t.Errorf("AppX elevation on Windows build %d error codes = %q/%q, want empty", build, attempt.ErrorCode, attempt.LastErrorCode)
		}
		verifyWindowsLabAppxAttemptRecord(t, attempt, "success", "")
		return
	}
	if known {
		if attempt.Status != privilege.StatusNone {
			t.Errorf("AppX unsupported elevation on Windows build %d status = %q, want %q", build, attempt.Status, privilege.StatusNone)
		}
		if attempt.ErrorCode != privilege.CodeAppxUnsupportedBuild {
			t.Errorf("AppX unsupported elevation on Windows build %d error code = %q, want %q", build, attempt.ErrorCode, privilege.CodeAppxUnsupportedBuild)
		}
		if attempt.LastErrorCode != privilege.CodeAppxUnsupportedBuild {
			t.Errorf("AppX unsupported elevation on Windows build %d last_error_code = %q, want %q", build, attempt.LastErrorCode, privilege.CodeAppxUnsupportedBuild)
		}
		verifyWindowsLabAppxAttemptRecord(t, attempt, "failed", privilege.CodeAppxUnsupportedBuild)
		return
	}
	if attempt.Success {
		if attempt.Status != privilege.StatusElevated {
			t.Errorf("AppX elevation on unknown Windows build %d status = %q, want %q", build, attempt.Status, privilege.StatusElevated)
		}
		verifyWindowsLabAppxAttemptRecord(t, attempt, "success", "")
		return
	}
	if attempt.Status != privilege.StatusNone {
		t.Errorf("AppX elevation on unknown Windows build %d status = %q, want %q", build, attempt.Status, privilege.StatusNone)
	}
	record := verifyWindowsLabAppxAttemptRecord(t, attempt, "failed", "")
	if record.ErrorCode == "" {
		t.Errorf("AppX elevation on unknown Windows build %d returned an empty chain error code", build)
	}
	if attempt.ErrorCode != record.ErrorCode {
		t.Errorf("AppX elevation on unknown Windows build %d error code = %q, chain attempt code = %q", build, attempt.ErrorCode, record.ErrorCode)
	}
}

func verifyWindowsLabAppxAttemptRecord(t *testing.T, attempt windowsLabElevationResult, wantStatus, wantErrorCode string) privilege.ChainAttempt {
	t.Helper()
	if len(attempt.Attempts) != 1 {
		t.Errorf("AppX elevation returned %d chain attempts, want 1", len(attempt.Attempts))
		return privilege.ChainAttempt{}
	}
	record := attempt.Attempts[0]
	if record.ChainID != assets.PrivChainAppx {
		t.Errorf("AppX chain attempt ID = %q, want %q", record.ChainID, assets.PrivChainAppx)
	}
	if wantStatus != "" && record.Status != wantStatus {
		t.Errorf("AppX chain attempt status = %q, want %q (error_code=%q)", record.Status, wantStatus, record.ErrorCode)
	}
	if wantErrorCode != "" && record.ErrorCode != wantErrorCode {
		t.Errorf("AppX chain attempt error code = %q, want %q", record.ErrorCode, wantErrorCode)
	}
	return record
}

func windowsLabAppxMetadataSupported(build int) (bool, bool) {
	switch build {
	case windowsLabAppxBuild2022, windowsLabAppxBuild2025:
		return true, true
	case 9600, 14393:
		return false, true
	default:
		return false, false
	}
}

func verifyWindowsLabOutOfRangeAttempt(t *testing.T, attempt windowsLabElevationResult, chainID string) {
	t.Helper()
	if attempt.TransportErrorCode != "" {
		t.Errorf("out-of-range %s attempt transport error = %q (%s)", chainID, attempt.TransportErrorCode, attempt.TransportErrorText)
	}
	if attempt.Status != privilege.StatusNone {
		t.Errorf("out-of-range %s status = %q, want %q", chainID, attempt.Status, privilege.StatusNone)
	}
	if attempt.ErrorCode != privilege.CodeAllChainsFailed {
		t.Errorf("out-of-range %s error code = %q, want %q", chainID, attempt.ErrorCode, privilege.CodeAllChainsFailed)
	}
	if len(attempt.Attempts) != 0 {
		t.Errorf("out-of-range %s returned %d chain attempts, want 0", chainID, len(attempt.Attempts))
	}
	candidate, ok := findWindowsLabCandidate(attempt.Candidates, chainID)
	if !ok {
		t.Errorf("out-of-range %s attempt candidate list is missing %s", chainID, chainID)
		return
	}
	verifyWindowsLabCandidate(t, candidate, false, "windows_build_out_of_range")
}

func verifyWindowsLabElevatedState(t *testing.T, ctx context.Context, env *testEnv, siteID, originalIdentity string, attempt windowsLabElevationResult, label string) bool {
	t.Helper()
	verified := true
	view, err := env.svc.GetSitePrivilege(ctx, app.AdminActor(), siteID)
	if err != nil {
		t.Errorf("%s: get elevated privilege status: %v", label, err)
		return false
	}
	if view.Status != privilege.StatusElevated {
		t.Errorf("%s: privilege status = %q, want %q", label, view.Status, privilege.StatusElevated)
		verified = false
	}
	if view.CapabilityID == "" || attempt.CapabilityID == "" || view.CapabilityID != attempt.CapabilityID {
		t.Errorf("%s: capability_id after validation = %q, elevation response = %q", label, view.CapabilityID, attempt.CapabilityID)
		verified = false
	}
	if view.Identity != "NT AUTHORITY\\SYSTEM" {
		t.Errorf("%s: privilege identity = %q, want NT AUTHORITY\\SYSTEM", label, view.Identity)
		verified = false
	}
	if view.Scope != "host" || view.ExecutorKind != privilege.ExecutorWindowsToken {
		t.Errorf("%s: privilege scope/executor = %q/%q, want host/%s", label, view.Scope, view.ExecutorKind, privilege.ExecutorWindowsToken)
		verified = false
	}

	response := execWindowsLabCommand(t, ctx, env, siteID, "whoami", privilege.IdentityElevated)
	if !strings.EqualFold(strings.TrimSpace(response.Stdout), "nt authority\\system") {
		t.Errorf("%s: elevated whoami = %q, want NT AUTHORITY\\SYSTEM", label, strings.TrimSpace(response.Stdout))
		verified = false
	}
	verifyWindowsLabCommandMetadata(t, response, privilege.IdentityElevated, privilege.IdentityElevated, true, "host", privilege.ExecutorWindowsToken)
	originalResponse := execWindowsLabCommand(t, ctx, env, siteID, "whoami", privilege.IdentityOriginal)
	if !strings.EqualFold(strings.TrimSpace(originalResponse.Stdout), strings.TrimSpace(originalIdentity)) {
		t.Errorf("%s: original whoami = %q, want %q", label, strings.TrimSpace(originalResponse.Stdout), originalIdentity)
		verified = false
	}
	verifyWindowsLabCommandMetadata(t, originalResponse, privilege.IdentityOriginal, privilege.IdentityOriginal, false, "", "native")
	return verified
}

func runWindowsLabElevatedChecks(t *testing.T, ctx context.Context, env *testEnv, siteID string) {
	t.Helper()
	verifyWindowsLabAlreadyElevated(t, ctx, env, siteID)
	verifyWindowsLabInternalPluginIsolation(t, ctx, env, siteID)
	verifyWindowsLabWildcardUnloadPreservesCapability(t, ctx, env, siteID)
	verifyWindowsLabElevatedCommandTimeout(t, ctx, env, siteID)
}

func verifyWindowsLabAlreadyElevated(t *testing.T, ctx context.Context, env *testEnv, siteID string) {
	t.Helper()
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, err := env.svc.ElevateSite(callCtx, app.AdminActor(), siteID, privilege.ElevateRequest{})
	if code := windowsLabErrorCode(err); code != privilege.CodeAlreadyElevated {
		t.Errorf("second elevation error code = %q, want %q (err=%v)", code, privilege.CodeAlreadyElevated, err)
	}
}

func verifyWindowsLabWildcardUnloadPreservesCapability(t *testing.T, ctx context.Context, env *testEnv, siteID string) {
	t.Helper()
	callCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	response, err := env.svc.UnloadSitePlugin(callCtx, app.AdminActor(), siteID, "*")
	if err != nil {
		t.Errorf("wildcard plugin unload failed: %v", err)
		return
	}
	if response == nil {
		t.Errorf("wildcard plugin unload returned no response")
		return
	}
	command := execWindowsLabCommand(t, ctx, env, siteID, "whoami", privilege.IdentityElevated)
	if !strings.EqualFold(strings.TrimSpace(command.Stdout), "nt authority\\system") {
		t.Errorf("whoami after wildcard plugin unload = %q, want NT AUTHORITY\\SYSTEM", strings.TrimSpace(command.Stdout))
	}
	verifyWindowsLabCommandMetadata(t, command, privilege.IdentityElevated, privilege.IdentityElevated, true, "host", privilege.ExecutorWindowsToken)
}

func verifyWindowsLabElevatedCommandTimeout(t *testing.T, ctx context.Context, env *testEnv, siteID string) {
	t.Helper()
	callCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	response, err := env.svc.ExecCommand(callCtx, app.AdminActor(), siteID, cmdexec.ExecRequest{
		Cmd:       "ping -n 8 127.0.0.1 >NUL",
		Shell:     "cmd",
		Identity:  privilege.IdentityElevated,
		TimeoutMS: 600,
	})
	if err != nil {
		t.Errorf("elevated command timeout execution failed: %v", err)
		return
	}
	if response == nil {
		t.Errorf("elevated command timeout returned no response")
		return
	}
	if !response.TimedOut || response.ExitCode != 124 {
		t.Errorf("elevated command timeout result = timed_out:%t exit_code:%d, want true/124", response.TimedOut, response.ExitCode)
	}
	verifyWindowsLabCommandMetadata(t, response, privilege.IdentityElevated, privilege.IdentityElevated, true, "host", privilege.ExecutorWindowsToken)
}

func runWindowsLabWorkerBusy(t *testing.T, ctx context.Context, env *testEnv, siteID, chainID string) *windowsLabConcurrencyResult {
	t.Helper()
	result := &windowsLabConcurrencyResult{
		ChainID:       chainID,
		ParallelCalls: windowsLabConcurrencyCallers,
	}
	request := privilege.ElevateRequest{Chains: []string{chainID}}
	for round := 1; round <= windowsLabConcurrencyRounds; round++ {
		calls := runWindowsLabConcurrentElevations(ctx, env, siteID, request)
		successCount := 0
		conflictCount := 0
		alreadyElevatedCount := 0
		unexpected := make([]string, 0)
		for _, call := range calls {
			if call.err != nil {
				code := windowsLabErrorCode(call.err)
				switch code {
				case privilege.CodeWorkerBusy:
					conflictCount++
				case privilege.CodeAlreadyElevated:
					alreadyElevatedCount++
				default:
					unexpected = append(unexpected, fmt.Sprintf("%s: %v", code, call.err))
				}
				continue
			}
			if call.response == nil {
				unexpected = append(unexpected, "empty_response")
				continue
			}
			switch call.response.Status {
			case privilege.StatusElevated:
				successCount++
			default:
				unexpected = append(unexpected, fmt.Sprintf("status=%s error=%s message=%s", call.response.Status, call.response.ErrorCode, call.response.LastErrorMessage))
			}
		}
		result.Rounds = round
		result.SuccessCount = successCount
		result.ConflictCount = conflictCount
		result.AlreadyElevatedCount = alreadyElevatedCount
		cleanupWindowsLabElevation(t, ctx, env, siteID)
		if len(unexpected) > 0 {
			t.Errorf("concurrent %s elevation returned unexpected results: %s", chainID, strings.Join(unexpected, "; "))
			return result
		}
		if successCount != 1 {
			t.Errorf("concurrent %s elevation success count = %d, want 1", chainID, successCount)
			return result
		}
		if conflictCount > 0 {
			return result
		}
	}
	t.Errorf("concurrent %s elevation did not observe %q after %d rounds", chainID, privilege.CodeWorkerBusy, windowsLabConcurrencyRounds)
	return result
}

func runWindowsLabConcurrentElevations(ctx context.Context, env *testEnv, siteID string, request privilege.ElevateRequest) []windowsLabElevationCall {
	start := make(chan struct{})
	results := make(chan windowsLabElevationCall, windowsLabConcurrencyCallers)
	var wg sync.WaitGroup
	wg.Add(windowsLabConcurrencyCallers)
	for range windowsLabConcurrencyCallers {
		go func() {
			defer wg.Done()
			<-start
			callCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
			response, err := env.svc.ElevateSite(callCtx, app.AdminActor(), siteID, request)
			cancel()
			results <- windowsLabElevationCall{response: response, err: err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	calls := make([]windowsLabElevationCall, 0, windowsLabConcurrencyCallers)
	for result := range results {
		calls = append(calls, result)
	}
	return calls
}

func verifyWindowsLabInternalPluginIsolation(t *testing.T, ctx context.Context, env *testEnv, siteID string) {
	t.Helper()
	listCtx, cancelList := context.WithTimeout(ctx, 40*time.Second)
	list, err := env.svc.ListSitePlugins(listCtx, app.AdminActor(), siteID)
	cancelList()
	if err != nil {
		t.Errorf("ListSitePlugins: %v", err)
	} else {
		for _, plugin := range list.Plugins {
			if privilege.IsInternalPluginID(plugin.PluginID) {
				t.Errorf("ListSitePlugins exposed cached internal plugin %q", plugin.PluginID)
			}
		}
		for _, builtin := range list.Builtins {
			if privilege.IsInternalPluginID(builtin.PluginID) {
				t.Errorf("ListSitePlugins exposed internal builtin %q", builtin.PluginID)
			}
		}
	}

	loadRequests := []app.LoadSitePluginInput{
		{BuiltinID: privilege.PluginID},
		{PluginID: privilege.PluginID},
		{PluginID: privilege.PluginID + "@" + privilege.PluginVer},
	}
	for _, request := range loadRequests {
		_, loadErr := env.svc.LoadSitePlugin(ctx, app.AdminActor(), siteID, request)
		code := windowsLabErrorCode(loadErr)
		if code != privilege.CodeInternalPlugin {
			t.Errorf("generic LoadSitePlugin(%q/%q) error code = %q, want %q (err=%v)", request.BuiltinID, request.PluginID, code, privilege.CodeInternalPlugin, loadErr)
		}
	}
	for _, pluginID := range []string{privilege.PluginID, privilege.PluginID + "@" + privilege.PluginVer} {
		_, unloadErr := env.svc.UnloadSitePlugin(ctx, app.AdminActor(), siteID, pluginID)
		code := windowsLabErrorCode(unloadErr)
		if code != privilege.CodeInternalPlugin {
			t.Errorf("generic UnloadSitePlugin(%q) error code = %q, want %q (err=%v)", pluginID, code, privilege.CodeInternalPlugin, unloadErr)
		}
	}

	requests := []app.ExecSitePluginInput{
		{PluginID: privilege.PluginID},
		{PluginID: privilege.PluginID, PluginVer: privilege.PluginVer},
		{PluginID: privilege.PluginID + "@" + privilege.PluginVer},
	}
	for _, request := range requests {
		_, err := env.svc.ExecSitePlugin(ctx, app.AdminActor(), siteID, request)
		code := windowsLabErrorCode(err)
		if code != privilege.CodeInternalPlugin {
			t.Errorf("generic ExecSitePlugin(%q ver=%q) error code = %q, want %q (err=%v)", request.PluginID, request.PluginVer, code, privilege.CodeInternalPlugin, err)
		}
	}
}

func verifyWindowsLabDesktopScreenshot(t *testing.T, ctx context.Context, env *testEnv, siteID string) {
	t.Helper()
	listCtx, cancelList := context.WithTimeout(ctx, 40*time.Second)
	list, err := env.svc.ListSitePlugins(listCtx, app.AdminActor(), siteID)
	cancelList()
	if err != nil {
		t.Errorf("desktop.screenshot ListSitePlugins: %v", err)
		return
	}
	var descriptor *app.BuiltinPluginDescriptor
	for i := range list.Builtins {
		if list.Builtins[i].PluginID == assets.PluginIDDesktopScreenshot {
			descriptor = &list.Builtins[i]
			break
		}
	}
	if descriptor == nil {
		t.Errorf("desktop.screenshot descriptor is missing from ListSitePlugins")
		return
	}
	if !descriptor.Supported || descriptor.SizeBytes <= 0 {
		t.Errorf("desktop.screenshot descriptor is unsupported or empty: %+v", *descriptor)
	}
	if descriptor.Variant != "net35-windows" && descriptor.Variant != "net8-windows" {
		t.Errorf("desktop.screenshot variant = %q, want net35-windows or net8-windows", descriptor.Variant)
	}

	loadCtx, cancelLoad := context.WithTimeout(ctx, 40*time.Second)
	loaded, err := env.svc.LoadSitePlugin(loadCtx, app.AdminActor(), siteID, app.LoadSitePluginInput{BuiltinID: assets.PluginIDDesktopScreenshot})
	cancelLoad()
	if err != nil {
		t.Errorf("desktop.screenshot LoadSitePlugin: %v", err)
		return
	}
	if loaded.PluginID != assets.PluginIDDesktopScreenshot {
		t.Errorf("desktop.screenshot LoadSitePlugin plugin_id = %q", loaded.PluginID)
	}

	probeCtx, cancelProbe := context.WithTimeout(ctx, 40*time.Second)
	probe, err := env.svc.ExecSitePlugin(probeCtx, app.AdminActor(), siteID, app.ExecSitePluginInput{
		BuiltinID: assets.PluginIDDesktopScreenshot,
		Args:      map[string]string{"action": "probe"},
	})
	cancelProbe()
	if err != nil {
		t.Errorf("desktop.screenshot probe: %v", err)
		return
	}
	if probe.Result["ok"] != "1" || probe.Result["action"] != "probe" || probe.Result["runtime"] != "dotnet" {
		t.Errorf("desktop.screenshot probe result = %+v", probe.Result)
		return
	}
	supported := probe.Result["supported"] == "1"
	reasonCode := strings.TrimSpace(probe.Result["reason_code"])
	if !supported && reasonCode == "" {
		t.Errorf("desktop.screenshot unavailable probe omitted reason_code: %+v", probe.Result)
	}

	sessionReason := reasonCode == "session_0" ||
		reasonCode == "non_interactive_window_station" ||
		reasonCode == "input_desktop_unavailable" ||
		reasonCode == "secure_desktop"
	if sessionReason || supported {
		captureCtx, cancelCapture := context.WithTimeout(ctx, 60*time.Second)
		capture, captureErr := env.svc.ExecSitePlugin(captureCtx, app.AdminActor(), siteID, app.ExecSitePluginInput{
			BuiltinID: assets.PluginIDDesktopScreenshot,
			Args:      map[string]string{"action": "capture", "inline": "0"},
		})
		cancelCapture()
		switch {
		case captureErr != nil:
			t.Errorf("desktop.screenshot capture: %v", captureErr)
		case sessionReason:
			if capture.Result["ok"] != "0" || capture.Result["error_code"] != "unsupported_session" || capture.Result["reason_code"] != reasonCode {
				t.Errorf("desktop.screenshot capture in unavailable session = %+v, want unsupported_session/%s", capture.Result, reasonCode)
			}
		default:
			if capture.Result["ok"] != "1" {
				t.Errorf("desktop.screenshot capture failed: %+v", capture.Result)
			} else {
				if capture.Result["mime_type"] != "image/png" || len(capture.Result["sha256"]) != 64 || capture.Result["path"] == "" {
					t.Errorf("desktop.screenshot capture metadata = %+v", capture.Result)
				}
				cleanupCtx, cancelCleanup := context.WithTimeout(ctx, 30*time.Second)
				_, deleteErr := env.svc.FileDelete(cleanupCtx, app.AdminActor(), siteID, fsmanager.DeleteRequest{Path: capture.Result["path"]})
				cancelCleanup()
				if deleteErr != nil {
					t.Errorf("desktop.screenshot cleanup %q: %v", capture.Result["path"], deleteErr)
				}
			}
		}
	}

	unloadCtx, cancelUnload := context.WithTimeout(ctx, 40*time.Second)
	unloaded, err := env.svc.UnloadSitePlugin(unloadCtx, app.AdminActor(), siteID, assets.PluginIDDesktopScreenshot)
	cancelUnload()
	if err != nil || unloaded.Unloaded < 1 {
		t.Errorf("desktop.screenshot UnloadSitePlugin: resp=%+v err=%v", unloaded, err)
	}

	reloadCtx, cancelReload := context.WithTimeout(ctx, 40*time.Second)
	reloaded, err := env.svc.LoadSitePlugin(reloadCtx, app.AdminActor(), siteID, app.LoadSitePluginInput{BuiltinID: assets.PluginIDDesktopScreenshot})
	cancelReload()
	if err != nil || reloaded.PluginID != assets.PluginIDDesktopScreenshot {
		t.Errorf("desktop.screenshot reload: resp=%+v err=%v", reloaded, err)
	}
}

func cleanupWindowsLabElevation(t *testing.T, ctx context.Context, env *testEnv, siteID string) {
	t.Helper()
	cleanupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	view, err := env.svc.UnelevateSite(cleanupCtx, app.AdminActor(), siteID)
	if err != nil {
		t.Errorf("unelevate site: %v", err)
		return
	}
	if view.Status != privilege.StatusNone {
		t.Errorf("status after unelevate = %q, want %q", view.Status, privilege.StatusNone)
	}
}

func runWindowsLabRecycle(t *testing.T, ctx context.Context, repoRoot string, env *testEnv, siteID string, site windowsLabSiteRef, originalIdentity, chainID string) *windowsLabRecycleResult {
	t.Helper()
	result := &windowsLabRecycleResult{Chain: chainID}
	if chainID != "" {
		attempt := attemptWindowsLabElevation(t, ctx, env, siteID, "recycle", chainID, privilege.ElevateRequest{Chains: []string{chainID}})
		if !attempt.Success {
			t.Errorf("recycle setup elevation with %s failed: status=%q code=%q error=%q", chainID, attempt.Status, attempt.ErrorCode, attempt.TransportErrorText)
			return result
		}
		result.BootInstanceIDBefore = attempt.BootInstanceID
		if result.BootInstanceIDBefore == "" {
			t.Errorf("elevation with %s returned an empty BootInstanceID", chainID)
		}
	}

	runWindowsLabControl(t, repoRoot, site.ID, "", "recycle")
	checkWindowsLabConnection(t, ctx, env, siteID)

	view, err := env.svc.GetSitePrivilege(ctx, app.AdminActor(), siteID)
	if err != nil {
		t.Fatalf("get privilege status after application pool recycle: %v", err)
	}
	result.StatusAfterRecycle = view.Status
	result.LastErrorCode = view.LastErrorCode
	if chainID == "" {
		if view.Status != privilege.StatusNone {
			t.Errorf("baseline status after application pool recycle = %q, want %q", view.Status, privilege.StatusNone)
		}
		restoredCommand := execWindowsLabCommand(t, ctx, env, siteID, "whoami", privilege.IdentityOriginal)
		result.OriginalIdentityAfter = strings.TrimSpace(restoredCommand.Stdout)
		if !strings.EqualFold(result.OriginalIdentityAfter, strings.TrimSpace(originalIdentity)) {
			t.Errorf("baseline identity after recycle = %q, want %q", result.OriginalIdentityAfter, originalIdentity)
		}
		verifyWindowsLabCommandMetadata(t, restoredCommand, privilege.IdentityOriginal, privilege.IdentityOriginal, false, "", "native")
		return result
	}
	if view.Status != privilege.StatusExpired {
		t.Errorf("status after application pool recycle = %q, want %q", view.Status, privilege.StatusExpired)
	}
	if view.LastErrorCode != privilege.CodeCapabilityExpired {
		t.Errorf("last_error_code after application pool recycle = %q, want %q", view.LastErrorCode, privilege.CodeCapabilityExpired)
	}

	_, err = execWindowsLabCommandResult(ctx, env, siteID, "whoami", privilege.IdentityElevated)
	result.ExecErrorCode = windowsLabErrorCode(err)
	if result.ExecErrorCode != privilege.CodeCapabilityExpired {
		t.Errorf("elevated command after recycle error code = %q, want %q (err=%v)", result.ExecErrorCode, privilege.CodeCapabilityExpired, err)
	}

	cleanupView, cleanupErr := env.svc.UnelevateSite(ctx, app.AdminActor(), siteID)
	if cleanupErr != nil {
		t.Errorf("unelevate expired capability: %v", cleanupErr)
	} else {
		result.UnelevatedStatus = cleanupView.Status
		if cleanupView.Status != privilege.StatusNone {
			t.Errorf("status after unelevating expired capability = %q, want %q", cleanupView.Status, privilege.StatusNone)
		}
	}
	restoredCommand := execWindowsLabCommand(t, ctx, env, siteID, "whoami", privilege.IdentityOriginal)
	result.OriginalIdentityAfter = strings.TrimSpace(restoredCommand.Stdout)
	if !strings.EqualFold(result.OriginalIdentityAfter, strings.TrimSpace(originalIdentity)) {
		t.Errorf("identity after recycle cleanup = %q, want %q", result.OriginalIdentityAfter, originalIdentity)
	}
	verifyWindowsLabCommandMetadata(t, restoredCommand, privilege.IdentityOriginal, privilege.IdentityOriginal, false, "", "native")
	return result
}

func checkWindowsLabConnection(t *testing.T, ctx context.Context, env *testEnv, siteID string) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err := env.svc.CheckConnection(callCtx, app.AdminActor(), siteID)
		cancel()
		if err == nil {
			return
		}
		lastErr = err
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("site did not reconnect after application pool recycle: %v", lastErr)
}

func runWindowsLabSpooler(t *testing.T, ctx context.Context, repoRoot string, env *testEnv, siteID string, site windowsLabSiteRef) *windowsLabSpoolerResult {
	t.Helper()
	result := &windowsLabSpoolerResult{
		SiteID:        site.ID,
		PrintEligible: windowsLabBuildInRange(site.OSBuild, windowsLabPrintMinBuild, windowsLabPrintMaxBuild),
	}
	stopped := false
	restored := false
	t.Cleanup(func() {
		if stopped && !restored {
			if _, err := runWindowsLabCLIResult(repoRoot, "control", "--host", site.Host, "--action", "start-spooler"); err != nil {
				t.Errorf("restore Spooler after test failure: %v", err)
			}
		}
	})

	runWindowsLabControl(t, repoRoot, "", site.Host, "stop-spooler")
	stopped = true
	attempt := attemptWindowsLabElevation(t, ctx, env, siteID, "spooler-stopped", assets.PrivChainPrint, privilege.ElevateRequest{
		Chains: []string{assets.PrivChainPrint},
	})
	result.ErrorCode = attempt.ErrorCode
	if result.ErrorCode == "" {
		result.ErrorCode = attempt.LastErrorCode
	}
	for _, chainAttempt := range attempt.Attempts {
		result.AttemptCodes = append(result.AttemptCodes, chainAttempt.ErrorCode)
	}
	if result.PrintEligible {
		if result.ErrorCode != privilege.CodeSpoolerStopped {
			t.Errorf("Print elevation with stopped Spooler error code = %q, want %q", result.ErrorCode, privilege.CodeSpoolerStopped)
		}
		if len(attempt.Attempts) == 0 {
			t.Errorf("Print elevation with stopped Spooler returned no chain attempts")
		}
		for _, chainAttempt := range attempt.Attempts {
			if chainAttempt.ChainID == assets.PrivChainPrint && chainAttempt.ErrorCode != privilege.CodeSpoolerStopped {
				t.Errorf("Print attempt with stopped Spooler error code = %q, want %q", chainAttempt.ErrorCode, privilege.CodeSpoolerStopped)
			}
		}
	} else {
		if attempt.Status != privilege.StatusNone {
			t.Errorf("out-of-range Print elevation with stopped Spooler status = %q, want %q", attempt.Status, privilege.StatusNone)
		}
		if result.ErrorCode != privilege.CodeAllChainsFailed {
			t.Errorf("out-of-range Print elevation with stopped Spooler error code = %q, want %q", result.ErrorCode, privilege.CodeAllChainsFailed)
		}
		if len(attempt.Attempts) != 0 {
			t.Errorf("out-of-range Print elevation with stopped Spooler returned %d chain attempts, want 0", len(attempt.Attempts))
		}
		candidate, ok := findWindowsLabCandidate(attempt.Candidates, assets.PrivChainPrint)
		if !ok {
			t.Errorf("out-of-range Print elevation candidate list is missing %s", assets.PrivChainPrint)
		} else {
			result.CandidateReason = candidate.Reason
			verifyWindowsLabCandidate(t, candidate, false, "windows_build_out_of_range")
		}
	}
	cleanupWindowsLabElevation(t, ctx, env, siteID)

	runWindowsLabControl(t, repoRoot, "", site.Host, "start-spooler")
	restored = true
	status := runWindowsLabControl(t, repoRoot, "", site.Host, "spooler-status")
	result.Restored = strings.EqualFold(status.Spooler, "Running")
	if !result.Restored {
		t.Errorf("Spooler status after restore = %q, want Running", status.Spooler)
	}
	return result
}

func windowsLabErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if privilegeErr, ok := errors.AsType[*privilege.Error](err); ok {
		return privilegeErr.Code
	}
	if commandErr, ok := errors.AsType[*cmdexec.Error](err); ok {
		return commandErr.Code
	}
	return "unclassified_error"
}

func firstWindowsLabAttemptChain(attempt windowsLabElevationResult) string {
	for _, chainAttempt := range attempt.Attempts {
		if chainAttempt.Status == "success" && chainAttempt.ChainID != "" {
			return chainAttempt.ChainID
		}
	}
	if attempt.ChainID != "" {
		return attempt.ChainID
	}
	return "default"
}

func selectWindowsLabSpoolerSite(sites []windowsLabSiteRef) map[string]string {
	selected := make(map[string]string)
	for _, site := range sites {
		if _, exists := selected[site.Host]; !exists {
			selected[site.Host] = site.ID
		}
	}
	return selected
}

func selectWindowsLabConcurrencySite(sites []windowsLabSiteRef) map[string]string {
	selected := make(map[string]string)
	for _, site := range sites {
		if windowsLabConcurrencyChainForBuild(site.OSBuild) == "" {
			continue
		}
		if _, exists := selected[site.Host]; !exists {
			selected[site.Host] = site.ID
		}
	}
	return selected
}

func selectWindowsLabAppxServiceSite(sites []windowsLabSiteRef) map[string]string {
	selected := make(map[string]string)
	for _, site := range sites {
		supported, known := windowsLabAppxMetadataSupported(site.OSBuild)
		if !known || !supported {
			continue
		}
		if _, exists := selected[site.Host]; !exists {
			selected[site.Host] = site.ID
		}
	}
	return selected
}

func prepareWindowsLabAppxServices(t *testing.T, repoRoot string, manifest windowsLabManifest) func() {
	t.Helper()
	type restoreRecord struct {
		host         string
		initialState string
	}
	probeHosts := make(map[string]bool)
	strictHosts := make(map[string]bool)
	hostOrder := make([]string, 0)
	for _, site := range manifest.Sites {
		supported, known := windowsLabAppxMetadataSupported(site.OSBuild)
		if known && !supported {
			continue
		}
		if !probeHosts[site.Host] {
			probeHosts[site.Host] = true
			hostOrder = append(hostOrder, site.Host)
		}
		if known && supported {
			strictHosts[site.Host] = true
		}
	}

	records := make([]restoreRecord, 0, len(hostOrder))
	for _, host := range hostOrder {
		status := runWindowsLabControl(t, repoRoot, "", host, "appx-status")
		initialState := strings.TrimSpace(status.AppxService)
		if initialState == "" {
			initialState = "NotFound"
		}
		if strings.EqualFold(initialState, "NotFound") {
			if strictHosts[host] {
				t.Fatalf("AppXSvc is not installed on %s", host)
			}
			continue
		}
		if strings.EqualFold(initialState, "Running") {
			continue
		}
		started, _, err := runWindowsLabControlResult(repoRoot, "", host, "start-appx")
		if err != nil {
			if strictHosts[host] {
				t.Fatalf("start AppXSvc on %s: %v", host, err)
			}
			t.Logf("AppXSvc could not be started on %s: %v", host, err)
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(started.AppxService), "Running") {
			if strictHosts[host] {
				t.Fatalf("AppXSvc on %s = %q after start, want Running", host, started.AppxService)
			}
			continue
		}
		records = append(records, restoreRecord{host: host, initialState: initialState})
	}

	var once sync.Once
	restore := func() {
		once.Do(func() {
			for _, record := range records {
				action := "stop-appx"
				if strings.EqualFold(record.initialState, "Running") {
					action = "start-appx"
				}
				result, output, err := runWindowsLabControlResult(repoRoot, "", record.host, action)
				if err != nil {
					t.Errorf("restore AppXSvc on %s to %s: %v\n%s", record.host, record.initialState, err, output)
					continue
				}
				if !strings.EqualFold(strings.TrimSpace(result.AppxService), record.initialState) {
					t.Errorf("AppXSvc on %s after restore = %q, want %q", record.host, result.AppxService, record.initialState)
				}
			}
		})
	}
	t.Cleanup(restore)
	return restore
}

func runWindowsLabAppxService(t *testing.T, ctx context.Context, repoRoot string, env *testEnv, siteID string, site windowsLabSiteRef) *windowsLabAppxServiceResult {
	t.Helper()
	supported, _ := windowsLabAppxMetadataSupported(site.OSBuild)
	result := &windowsLabAppxServiceResult{
		SiteID:       site.ID,
		AppxEligible: supported,
	}
	status := runWindowsLabControl(t, repoRoot, site.ID, "", "appx-status")
	result.InitialState = strings.TrimSpace(status.AppxService)
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		if strings.EqualFold(result.InitialState, "NotFound") {
			result.FinalState = result.InitialState
			result.Restored = true
			return
		}
		action := "stop-appx"
		if strings.EqualFold(result.InitialState, "Running") {
			action = "start-appx"
		}
		control, output, err := runWindowsLabControlResult(repoRoot, "", site.Host, action)
		if err != nil {
			t.Errorf("restore AppXSvc on %s: %v\n%s", site.Host, err, output)
			return
		}
		result.FinalState = strings.TrimSpace(control.AppxService)
		result.Restored = strings.EqualFold(result.FinalState, result.InitialState)
		if !result.Restored {
			t.Errorf("AppXSvc on %s after restore = %q, want %q", site.Host, result.FinalState, result.InitialState)
		}
	}
	t.Cleanup(restore)

	started := runWindowsLabControl(t, repoRoot, "", site.Host, "start-appx")
	if !strings.EqualFold(strings.TrimSpace(started.AppxService), "Running") {
		t.Errorf("AppXSvc on %s after start = %q, want Running", site.Host, started.AppxService)
	}
	stopped := runWindowsLabControl(t, repoRoot, "", site.Host, "stop-appx")
	if !strings.EqualFold(strings.TrimSpace(stopped.AppxService), "Stopped") {
		t.Errorf("AppXSvc on %s after stop = %q, want Stopped", site.Host, stopped.AppxService)
	}

	attempt := attemptWindowsLabElevation(t, ctx, env, siteID, "appx-stopped", assets.PrivChainAppx, privilege.ElevateRequest{
		Chains: []string{assets.PrivChainAppx},
	})
	result.ErrorCode = attempt.ErrorCode
	for _, chainAttempt := range attempt.Attempts {
		result.AttemptCodes = append(result.AttemptCodes, chainAttempt.ErrorCode)
	}
	if attempt.TransportErrorCode != "" {
		t.Errorf("AppX elevation with stopped AppXSvc transport error = %q (%s)", attempt.TransportErrorCode, attempt.TransportErrorText)
	}
	if !attempt.Success || attempt.Status != privilege.StatusElevated {
		t.Errorf("AppX elevation with stopped AppXSvc status = %q, want %q", attempt.Status, privilege.StatusElevated)
	}
	if result.ErrorCode != "" || attempt.LastErrorCode != "" {
		t.Errorf("AppX elevation with stopped AppXSvc error codes = %q/%q, want empty", result.ErrorCode, attempt.LastErrorCode)
	}
	verifyWindowsLabAppxAttemptRecord(t, attempt, "success", "")
	afterAutoStart := runWindowsLabControl(t, repoRoot, "", site.Host, "appx-status")
	if !strings.EqualFold(strings.TrimSpace(afterAutoStart.AppxService), "Running") {
		t.Errorf("AppXSvc on %s after AppX auto-start = %q, want Running", site.Host, afterAutoStart.AppxService)
	}
	cleanupWindowsLabElevation(t, ctx, env, siteID)
	restore()
	return result
}

func verifyWindowsLabCrashEvents(t *testing.T, repoRoot string, manifest windowsLabManifest, startedAt time.Time) []windowsLabHostCrashResult {
	t.Helper()
	since := startedAt.UTC().Format(time.RFC3339)
	seen := make(map[string]bool)
	hosts := make([]string, 0)
	for _, site := range manifest.Sites {
		if site.Host == "" || seen[site.Host] {
			continue
		}
		seen[site.Host] = true
		hosts = append(hosts, site.Host)
	}
	results := make([]windowsLabHostCrashResult, 0, len(hosts))
	for _, host := range hosts {
		entry := windowsLabHostCrashResult{Host: host, Since: since}
		control, output, err := runWindowsLabControlResult(repoRoot, "", host, "crash-events", "--since", since)
		if err != nil {
			entry.Error = err.Error()
			t.Errorf("query crash events on %s: %v\n%s", host, err, output)
			results = append(results, entry)
			continue
		}
		entry.Events = append(entry.Events, control.CrashEvents...)
		if len(entry.Events) > 0 {
			labels := make([]string, 0, len(entry.Events))
			for _, event := range entry.Events {
				labels = append(labels, fmt.Sprintf("%s record=%d provider=%s id=%d", event.TimeCreated, event.RecordID, event.Provider, event.EventID))
			}
			t.Errorf("host %s recorded %d crash-related Windows events: %s", host, len(entry.Events), strings.Join(labels, "; "))
		}
		results = append(results, entry)
	}
	return results
}

func verifyWindowsLabManifestCoverage(t *testing.T, manifest windowsLabManifest) {
	t.Helper()
	if strings.TrimSpace(os.Getenv("NOONE_WINDOWS_LAB_REQUIRE_FULL_MATRIX")) == "0" {
		return
	}
	type buildCoverage struct {
		hasASHXv4       bool
		hasASHXv2       bool
		hasInProcess    bool
		hasOutOfProcess bool
	}
	builds := make(map[int]*buildCoverage)
	for _, site := range manifest.Sites {
		coverage := builds[site.OSBuild]
		if coverage == nil {
			coverage = &buildCoverage{}
			builds[site.OSBuild] = coverage
		}
		switch {
		case site.Profile == "iis-ashx" && strings.HasPrefix(strings.ToLower(site.ManagedRuntimeVersion), "v4"):
			coverage.hasASHXv4 = true
		case site.Profile == "iis-ashx" && strings.HasPrefix(strings.ToLower(site.ManagedRuntimeVersion), "v2"):
			coverage.hasASHXv2 = true
		case site.Profile == "aspnet-core" && strings.EqualFold(site.HostingModel, "InProcess"):
			coverage.hasInProcess = true
		case site.Profile == "aspnet-core" && strings.EqualFold(site.HostingModel, "OutOfProcess"):
			coverage.hasOutOfProcess = true
		}
	}
	for build, coverage := range builds {
		if !coverage.hasASHXv4 {
			t.Errorf("Windows build %d has no .NET Framework 4.x IIS ASHX site", build)
		}
		if !coverage.hasASHXv2 {
			t.Errorf("Windows build %d has no .NET Framework 2.0 IIS ASHX site", build)
		}
		if !coverage.hasInProcess {
			t.Errorf("Windows build %d has no ASP.NET Core InProcess site", build)
		}
		if !coverage.hasOutOfProcess {
			t.Errorf("Windows build %d has no ASP.NET Core OutOfProcess site", build)
		}
	}
	if len(builds) < 4 {
		t.Errorf("Windows lab matrix covers %d distinct Windows builds, want at least 4", len(builds))
	}
}

func buildWindowsLabReport(manifestPath string, manifest windowsLabManifest, results []windowsLabSiteResult, crashResults []windowsLabHostCrashResult) windowsLabReport {
	builds := make(map[int]bool)
	hosts := make(map[string]bool)
	verified := 0
	for i := range results {
		hosts[results[i].Host] = true
		builds[results[i].OSBuild] = true
		verified += len(results[i].VerifiedChains)
	}
	return windowsLabReport{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Manifest:    manifestPath,
		Sites:       results,
		Summary: windowsLabReportSummary{
			SiteCount:          len(results),
			VerifiedChainCount: verified,
			HostCount:          len(hosts),
			BuildCount:         len(builds),
		},
		CrashEvents: crashResults,
	}
}

func writeWindowsLabReport(path string, report windowsLabReport) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}
