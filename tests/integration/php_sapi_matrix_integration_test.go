package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/comm/traffic"
	"noone/internal/diag"
	"noone/internal/portscan"
)

const (
	phpCLIServerGateValue      = "php-cli-server-gate"
	phpCLIServerWebRoot        = "/var/www/html"
	phpCLIServerPort           = "8080/tcp"
	phpCLIServerConcurrencyEnv = "NOONE_PHP_CLI_MATRIX_CONCURRENCY"

	frankenPHPGateValue      = "php-frankenphp-gate"
	frankenPHPWebRoot        = "/app/public"
	frankenPHPConcurrencyEnv = "NOONE_FRANKENPHP_MATRIX_CONCURRENCY"
)

var phpCLIServerTargets = []phpMatrixTarget{
	{
		version:              "5.6-cli",
		image:                "php:5.6-cli-alpine",
		port:                 phpCLIServerPort,
		phpPrefix:            "5.6.",
		expectedSAPI:         "cli-server",
		expectedServerPrefix: "PHP",
	},
	{
		version:                "7.4-cli",
		image:                  "php:7.4-cli-alpine",
		port:                   phpCLIServerPort,
		phpPrefix:              "7.4.",
		expectedSAPI:           "cli-server",
		expectedServerPrefix:   "PHP",
		fullPlugins:            true,
		expectedPluginVariants: php53PluginVariants,
		portScanTargetPort:     8080,
		httpRepeaterBaseURL:    "http://127.0.0.1:8081",
		procNameHints:          []string{"php"},
		requirePIDCorrelation:  true,
	},
	{
		version:                "8.4-cli",
		image:                  "php:8.4-cli-alpine",
		port:                   phpCLIServerPort,
		phpPrefix:              "8.4.",
		expectedSAPI:           "cli-server",
		expectedServerPrefix:   "PHP",
		fullPlugins:            true,
		expectedPluginVariants: php80LinuxPluginVariants,
		portScanTargetPort:     8080,
		httpRepeaterBaseURL:    "http://127.0.0.1:8081",
		procNameHints:          []string{"php"},
		requirePIDCorrelation:  true,
	},
	{
		version:              "8.5-cli",
		image:                "php:8.5-cli-alpine",
		port:                 phpCLIServerPort,
		phpPrefix:            "8.5.",
		expectedSAPI:         "cli-server",
		expectedServerPrefix: "PHP",
	},
}

var frankenPHPTargets = []phpMatrixTarget{
	{
		version:      "frankenphp-8.2",
		image:        "dunglas/frankenphp:1-php8.2",
		phpPrefix:    "8.2.",
		expectedSAPI: "frankenphp",
	},
	{
		version:      "frankenphp-8.3",
		image:        "dunglas/frankenphp:1-php8.3",
		phpPrefix:    "8.3.",
		expectedSAPI: "frankenphp",
	},
	{
		version:                "frankenphp-8.4",
		image:                  "dunglas/frankenphp:1-php8.4",
		phpPrefix:              "8.4.",
		expectedSAPI:           "frankenphp",
		fullPlugins:            true,
		expectedPluginVariants: php80LinuxPluginVariants,
		expectBash:             true,
		portScanTargetPort:     80,
		procNameHints:          []string{"frankenphp"},
		requirePIDCorrelation:  true,
	},
	{
		version:      "frankenphp-8.5",
		image:        "dunglas/frankenphp:1-php8.5",
		phpPrefix:    "8.5.",
		expectedSAPI: "frankenphp",
	},
}

func startPHPCLIServerMatrixContainer(t *testing.T, ctx context.Context, target phpMatrixTarget) *phpMatrixContainer {
	t.Helper()
	prependDst := phpCLIServerWebRoot + "/" + phpMatrixPrependScriptName
	// PHP 7.4 CLI-Server workers bind separate SO_REUSEPORT sockets, so a request
	// looped back to the busy worker's own port can wait until the request times out.
	repeaterTargetCmd := "(unset PHP_CLI_SERVER_WORKERS; exec php -S 127.0.0.1:8081 -t " + phpCLIServerWebRoot + ") >/tmp/php-repeater-target.log 2>&1 & until php -r 'exit(@fsockopen(\"127.0.0.1\", 8081) ? 0 : 1);'; do sleep 0.1; done; exec php -d auto_prepend_file=" + prependDst + " -S 0.0.0.0:8080 -t " + phpCLIServerWebRoot
	if !target.fullPlugins {
		repeaterTargetCmd = "exec php -d auto_prepend_file=" + prependDst + " -S 0.0.0.0:8080 -t " + phpCLIServerWebRoot
	}
	files := []testcontainers.ContainerFile{
		{
			Reader:            strings.NewReader(phpMatrixBusinessPage),
			ContainerFilePath: phpCLIServerWebRoot + "/" + phpMatrixBusinessName,
			FileMode:          0o644,
		},
		{
			Reader:            strings.NewReader("<?php\n"),
			ContainerFilePath: prependDst,
			FileMode:          0o644,
		},
	}
	return startPHPMatrixContainer(t, ctx, target, phpMatrixContainerSpec{
		webRoot:          phpCLIServerWebRoot,
		prependMode:      phpPrependGlobal,
		prependGlobalDst: prependDst,
		files:            files,
		extraOpts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{
				"PHP_CLI_SERVER_WORKERS": "4",
			}),
			testcontainers.WithCmd("sh", "-c", repeaterTargetCmd),
		},
	})
}

func startFrankenPHPMatrixContainer(t *testing.T, ctx context.Context, target phpMatrixTarget) *phpMatrixContainer {
	t.Helper()
	prependDst := frankenPHPWebRoot + "/" + phpMatrixPrependScriptName
	files := []testcontainers.ContainerFile{
		{
			Reader:            strings.NewReader(phpMatrixBusinessPage),
			ContainerFilePath: frankenPHPWebRoot + "/" + phpMatrixBusinessName,
			FileMode:          0o644,
		},
		{
			Reader:            strings.NewReader("<?php\n"),
			ContainerFilePath: prependDst,
			FileMode:          0o644,
		},
		{
			Reader:            strings.NewReader("auto_prepend_file = " + prependDst + "\n"),
			ContainerFilePath: "/usr/local/etc/php/conf.d/zz-noone-prepend.ini",
			FileMode:          0o644,
		},
	}
	return startPHPMatrixContainer(t, ctx, target, phpMatrixContainerSpec{
		webRoot:          frankenPHPWebRoot,
		prependMode:      phpPrependGlobal,
		prependGlobalDst: prependDst,
		files:            files,
		extraOpts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{
				"SERVER_NAME": ":80",
			}),
		},
	})
}

func TestPHPCLIServerMatrixScriptToDiagnostics(t *testing.T) {
	runPHPContainerMatrix(t, phpMatrixSuiteConfig{
		sitePrefix:     "PHP CLI-Server",
		gateValue:      phpCLIServerGateValue,
		concurrencyEnv: phpCLIServerConcurrencyEnv,
		targets:        phpCLIServerTargets,
		profiles:       phpDefaultProfiles,
		start:          startPHPCLIServerMatrixContainer,
	})
}

func TestFrankenPHPMatrixScriptToDiagnostics(t *testing.T) {
	runPHPContainerMatrix(t, phpMatrixSuiteConfig{
		sitePrefix:     "FrankenPHP",
		gateValue:      frankenPHPGateValue,
		concurrencyEnv: frankenPHPConcurrencyEnv,
		targets:        frankenPHPTargets,
		profiles:       phpDefaultProfiles,
		start:          startFrankenPHPMatrixContainer,
	})
}

type phpRuntimeEdgeCase struct {
	name   string
	target phpMatrixTarget
	run    func(t *testing.T, ctx context.Context, target phpMatrixTarget)
}

type phpRuntimeEdgeScenario struct {
	name         string
	timeoutUnits int
	cases        []phpRuntimeEdgeCase
}

var phpRuntimeEdgeScenarios = []phpRuntimeEdgeScenario{
	{
		name:         "traffic_profiles_matrix",
		timeoutUnits: 2,
		cases: []phpRuntimeEdgeCase{
			{
				target: phpMatrixTarget{
					version:              "8.4-profiles",
					image:                "php:8.4-apache",
					phpPrefix:            "8.4.",
					expectedSAPI:         "apache2handler",
					expectedServerPrefix: "Apache",
				},
				run: runPHPEdgeTrafficProfiles,
			},
		},
	},
	{
		name:         "disable_functions_fallback",
		timeoutUnits: 2,
		cases: []phpRuntimeEdgeCase{
			{
				name: "fallback_exec_and_fsockopen",
				target: phpMatrixTarget{
					version:              "8.4-disabled-partial",
					image:                "php:8.4-apache",
					phpPrefix:            "8.4.",
					expectedSAPI:         "apache2handler",
					expectedServerPrefix: "Apache",
				},
				run: runPHPEdgeDisableFunctionsPartial,
			},
			{
				name: "all_exec_disabled",
				target: phpMatrixTarget{
					version:              "8.4-disabled-all",
					image:                "php:8.4-apache",
					phpPrefix:            "8.4.",
					expectedSAPI:         "apache2handler",
					expectedServerPrefix: "Apache",
				},
				run: runPHPEdgeDisableFunctionsAll,
			},
		},
	},
	{
		name:         "inline_stateless_bootstrap",
		timeoutUnits: 2,
		cases: []phpRuntimeEdgeCase{
			{
				target: phpMatrixTarget{
					version:              "8.4-inline-stateless",
					image:                "php:8.4-apache",
					phpPrefix:            "8.4.",
					expectedSAPI:         "apache2handler",
					expectedServerPrefix: "Apache",
				},
				run: runPHPEdgeInlineStateless,
			},
		},
	},
	{
		name:         "apcu_shared_cache",
		timeoutUnits: 3,
		cases: []phpRuntimeEdgeCase{
			{
				target: phpMatrixTarget{
					version:                "8.3-apcu",
					image:                  "webdevops/php-apache:8.3",
					phpPrefix:              "8.3.",
					expectedSAPI:           "fpm-fcgi",
					expectedServerPrefix:   "Apache",
					fullPlugins:            true,
					expectedPluginVariants: php80LinuxPluginVariants,
					expectBash:             true,
					expectCacheMode:        "apcu",
					portScanTargetPort:     80,
					procNameHints:          []string{"php-fpm", "apache2"},
				},
				run: runPHPEdgeAPCuSharedCache,
			},
		},
	},
}

func phpRuntimeEdgeCasePath(scenarioName, caseName string) string {
	if caseName == "" {
		return scenarioName
	}
	return scenarioName + "/" + caseName
}

func buildPHPRuntimeEdgeRuns(scenarios []phpRuntimeEdgeScenario, filter string) []phpRuntimeEdgeScenario {
	matched := make([]phpRuntimeEdgeScenario, 0, len(scenarios))
	for _, scenario := range scenarios {
		cases := make([]phpRuntimeEdgeCase, 0, len(scenario.cases))
		for _, c := range scenario.cases {
			casePath := phpRuntimeEdgeCasePath(scenario.name, c.name)
			if !phpMatrixMatchesFilter(filter, casePath, c.target.version, c.target.image) {
				continue
			}
			cases = append(cases, c)
		}
		if len(cases) == 0 {
			continue
		}
		matched = append(matched, phpRuntimeEdgeScenario{
			name:         scenario.name,
			timeoutUnits: scenario.timeoutUnits,
			cases:        cases,
		})
	}
	return matched
}

func TestPHPRuntimeEdgeScenarios(t *testing.T) {
	filter := strings.TrimSpace(os.Getenv(phpMatrixFilterEnv))
	scenarios := buildPHPRuntimeEdgeRuns(phpRuntimeEdgeScenarios, filter)
	if len(scenarios) == 0 {
		handleEmptyPHPMatrixSelection(t, "PHP Runtime Edge", filter)
		return
	}
	javaMatrixRequireDocker(t)
	var maxScenarioTimeout time.Duration
	for _, scenario := range scenarios {
		maxScenarioTimeout = max(maxScenarioTimeout, phpMatrixTargetTimeout(scenario.timeoutUnits))
	}
	requireContainerMatrixTimeoutBudget(t, maxScenarioTimeout)

	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), phpMatrixTargetTimeout(scenario.timeoutUnits))
			defer cancel()

			if len(scenario.cases) == 1 && scenario.cases[0].name == "" {
				c := scenario.cases[0]
				c.run(t, ctx, c.target)
				return
			}
			for _, c := range scenario.cases {
				t.Run(c.name, func(t *testing.T) {
					c.run(t, ctx, c.target)
				})
			}
		})
	}
}

func runPHPEdgeTrafficProfiles(t *testing.T, ctx context.Context, target phpMatrixTarget) {
	t.Helper()
	ctr := startPHPApacheMatrixContainer(t, ctx, target)

	for _, profile := range traffic.BuiltinTrafficProfiles() {
		if profile.EffectiveProtocol() != traffic.ProtocolHTTP {
			continue
		}
		t.Run(profile.ID, func(t *testing.T) {
			env := newTestEnv(t)
			site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
				Name:             "PHP TrafficProfile " + profile.ID,
				Runtime:          "php",
				TrafficProfileID: profile.ID,
			})
			if err != nil {
				t.Fatalf("CreateSite(%s): %v", profile.ID, err)
			}
			gen := generatePHPMatrixScript(t, ctx, env.svc, site.ID, "standalone")
			scriptName := phpMatrixScriptFilename("tp-" + profile.ID)
			remote := ctr.writeFile(t, ctx, scriptName, gen.Content)
			defer ctr.removeFile(remote)

			endpoint := ctr.baseURL + "/" + scriptName
			if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
				t.Fatalf("UpdateSite(%s): %v", profile.ID, err)
			}
			res, err := env.svc.ConnectSite(ctx, app.AdminActor(), site.ID)
			if err != nil {
				t.Fatalf("ConnectSite(%s) %s: %v\n%s", profile.ID, endpoint, err, ctr.diagnostics())
			}
			if !strings.HasPrefix(res.RuntimeReported, "php 8.4.") {
				t.Fatalf("ConnectSite(%s) runtime = %q, want prefix php 8.4.", profile.ID, res.RuntimeReported)
			}
			if !traffic.IsBodyCarrier(profile.Request.Carrier.Type) {
				// Non-body carriers (header/cookie/query) cap each wire frame at 4 KiB;
				// handshake + ping succeed while staging the 16 KiB diag.sys_info plugin reports carrier limit.
				if res.AutoCollected || !strings.Contains(res.AutoCollectErr, "payload_exceeds_carrier_limit") {
					t.Fatalf("non-body profile %s expected payload_exceeds_carrier_limit, got auto=%v err=%q",
						profile.ID, res.AutoCollected, res.AutoCollectErr)
				}
				rtLabel, pingErr := env.svc.CheckConnection(ctx, app.AdminActor(), site.ID)
				if pingErr != nil || !strings.HasPrefix(rtLabel, "php 8.4.") {
					t.Fatalf("CheckConnection(%s) failed: runtime=%q err=%v", profile.ID, rtLabel, pingErr)
				}
				return
			}
			if !res.AutoCollected || res.InitialSnapshot == nil {
				t.Fatalf("ConnectSite(%s) did not auto-collect diagnostics: runtime=%q auto=%v err=%q",
					profile.ID, res.RuntimeReported, res.AutoCollected, res.AutoCollectErr)
			}
			var snapshot diag.SysInfoSnapshot
			if err := json.Unmarshal([]byte(res.InitialSnapshot.BodyJSON), &snapshot); err != nil {
				t.Fatalf("unmarshal snapshot(%s): %v", profile.ID, err)
			}
			assertPHPMatrixDiagnostics(t, &snapshot, target)
		})
	}
}

func runPHPEdgeDisableFunctionsPartial(t *testing.T, ctx context.Context, target phpMatrixTarget) {
	t.Helper()
	ctr := startPHPMatrixContainer(t, ctx, target, phpMatrixContainerSpec{
		webRoot: phpApacheWebRoot,
		logCmd:  phpApacheErrorLogs,
		files: []testcontainers.ContainerFile{
			{
				Reader:            strings.NewReader(phpMatrixBusinessPage),
				ContainerFilePath: phpApacheWebRoot + "/" + phpMatrixBusinessName,
				FileMode:          0o644,
			},
			{
				Reader:            strings.NewReader("disable_functions = proc_open,stream_socket_client\n"),
				ContainerFilePath: "/usr/local/etc/php/conf.d/zz-disable.ini",
				FileMode:          0o644,
			},
		},
	})

	env := newTestEnv(t)
	actor := app.AdminActor()
	tp := phpMatrixTrafficProfile("php-edge-disable-partial", "php-edge-disable-partial")
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:           "PHP disable_functions partial",
		Runtime:        "php",
		TrafficProfile: tp,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	gen := generatePHPMatrixScript(t, ctx, env.svc, site.ID, "standalone")
	remote := ctr.writeFile(t, ctx, "noone-disable.php", gen.Content)
	defer ctr.removeFile(remote)

	endpoint := ctr.baseURL + "/noone-disable.php"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	connRes, err := env.svc.ConnectSite(ctx, actor, site.ID)
	if err != nil {
		t.Fatalf("ConnectSite: %v\n%s", err, ctr.diagnostics())
	}
	if !connRes.AutoCollected || connRes.InitialSnapshot == nil {
		t.Fatalf("ConnectSite did not auto-collect diagnostics: auto=%v err=%q", connRes.AutoCollected, connRes.AutoCollectErr)
	}
	var snap diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(connRes.InitialSnapshot.BodyJSON), &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if snap.Extensions == nil || !slices.Contains(snap.Extensions.DisabledFunctions, "proc_open") || !slices.Contains(snap.Extensions.DisabledFunctions, "stream_socket_client") {
		t.Fatalf("diag.extensions.disabled_functions missing expected entries: %+v", snap.Extensions)
	}
	if snap.SecurityContext == nil || !slices.Contains(snap.SecurityContext.SandboxRestrictions, "disable_functions") {
		t.Fatalf("diag.security_context missing disable_functions: %+v", snap.SecurityContext)
	}

	cmdRes, err := env.svc.ExecCommand(ctx, actor, site.ID, cmdexec.ExecRequest{
		Cmd: "echo NOONE_EXEC_FALLBACK_OK",
		Cwd: "/tmp",
	})
	if err != nil {
		t.Fatalf("ExecCommand(fallback exec): %v", err)
	}
	if cmdRes.ExitCode != 0 || cmdRes.Backend != "exec" || !strings.Contains(cmdRes.Stdout, "NOONE_EXEC_FALLBACK_OK") {
		t.Fatalf("expected cmd.exec fallback to backend=exec, got %+v", cmdRes)
	}

	scanRes, err := env.svc.ScanPorts(ctx, actor, site.ID, portscan.ScanRequest{
		IP:    "127.0.0.1",
		Ports: []int{80, 65534},
	})
	if err != nil {
		t.Fatalf("ScanPorts(fallback fsockopen): %v", err)
	}
	if scanRes.Backend != "fsockopen" || !slices.Contains(scanRes.OpenPorts, 80) || slices.Contains(scanRes.OpenPorts, 65534) {
		t.Fatalf("expected net.port_scan fallback to backend=fsockopen with port 80 open, got %+v", scanRes)
	}
}

func runPHPEdgeDisableFunctionsAll(t *testing.T, ctx context.Context, target phpMatrixTarget) {
	t.Helper()
	ctr := startPHPMatrixContainer(t, ctx, target, phpMatrixContainerSpec{
		webRoot: phpApacheWebRoot,
		logCmd:  phpApacheErrorLogs,
		files: []testcontainers.ContainerFile{
			{
				Reader:            strings.NewReader(phpMatrixBusinessPage),
				ContainerFilePath: phpApacheWebRoot + "/" + phpMatrixBusinessName,
				FileMode:          0o644,
			},
			{
				Reader:            strings.NewReader("disable_functions = proc_open,exec,shell_exec,passthru,system,popen\n"),
				ContainerFilePath: "/usr/local/etc/php/conf.d/zz-disable.ini",
				FileMode:          0o644,
			},
		},
	})

	env := newTestEnv(t)
	actor := app.AdminActor()
	tp := phpMatrixTrafficProfile("php-edge-disable-all", "php-edge-disable-all")
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:           "PHP disable_functions all",
		Runtime:        "php",
		TrafficProfile: tp,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	gen := generatePHPMatrixScript(t, ctx, env.svc, site.ID, "standalone")
	remote := ctr.writeFile(t, ctx, "noone-disable-all.php", gen.Content)
	defer ctr.removeFile(remote)

	endpoint := ctr.baseURL + "/noone-disable-all.php"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite: %v\n%s", err, ctr.diagnostics())
	}

	_, err = env.svc.ExecCommand(ctx, actor, site.ID, cmdexec.ExecRequest{Cmd: "echo hi"})
	var cmdErr *cmdexec.Error
	if !errors.As(err, &cmdErr) || cmdErr.Code != "exec_disabled" {
		t.Fatalf("ExecCommand with all exec functions disabled: got %v, want exec_disabled", err)
	}
}

func runPHPEdgeInlineStateless(t *testing.T, ctx context.Context, target phpMatrixTarget) {
	t.Helper()
	// Restrict PHP scripts with open_basedir=/var/www/html (production hardened hosting setup):
	// PHP's C core still buffers POST bodies normally, while the PHP bootstrap stub observes
	// sys_get_temp_dir() outside open_basedir (caps&3 == 0) and exercises OpStageInline stateless mode.
	ctr := startPHPMatrixContainer(t, ctx, target, phpMatrixContainerSpec{
		webRoot: phpApacheWebRoot,
		logCmd:  phpApacheErrorLogs,
		files: []testcontainers.ContainerFile{
			{
				Reader:            strings.NewReader(phpMatrixBusinessPage),
				ContainerFilePath: phpApacheWebRoot + "/" + phpMatrixBusinessName,
				FileMode:          0o644,
			},
			{
				Reader:            strings.NewReader("open_basedir = /var/www/html\ndisplay_errors = Off\n"),
				ContainerFilePath: "/usr/local/etc/php/conf.d/zz-open-basedir.ini",
				FileMode:          0o644,
			},
		},
	})

	env := newTestEnv(t)
	actor := app.AdminActor()
	tp := phpMatrixTrafficProfile("php-edge-inline", "php-edge-inline")
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:           "PHP inline stateless bootstrap",
		Runtime:        "php",
		TrafficProfile: tp,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	gen := generatePHPMatrixScript(t, ctx, env.svc, site.ID, "standalone")
	remote := ctr.writeFile(t, ctx, "noone-inline.php", gen.Content)
	defer ctr.removeFile(remote)

	endpoint := ctr.baseURL + "/noone-inline.php"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	connRes, err := env.svc.ConnectSite(ctx, actor, site.ID)
	if err != nil {
		t.Fatalf("ConnectSite(inline stateless): %v\n%s", err, ctr.diagnostics())
	}
	if !connRes.AutoCollected || connRes.InitialSnapshot == nil {
		t.Fatalf("ConnectSite(inline stateless) did not auto-collect diagnostics: runtime=%q auto=%v err=%q %s\n%s",
			connRes.RuntimeReported, connRes.AutoCollected, connRes.AutoCollectErr, diagnosticRunDetail(t, ctx, env, site.ID), ctr.diagnostics())
	}
	var snap diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(connRes.InitialSnapshot.BodyJSON), &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if snap.Filesystem == nil || snap.Filesystem.TempWritable == nil || *snap.Filesystem.TempWritable {
		t.Fatalf("expected temp_writable=false in inline stateless container, got %+v", snap.Filesystem)
	}
	if snap.Filesystem.OpenBasedir == nil || *snap.Filesystem.OpenBasedir != phpApacheWebRoot {
		t.Fatalf("expected open_basedir=%q, got %+v", phpApacheWebRoot, snap.Filesystem)
	}
	if snap.SecurityContext == nil || !slices.Contains(snap.SecurityContext.SandboxRestrictions, "open_basedir") {
		t.Fatalf("expected security_context.sandbox_restrictions to include open_basedir, got %+v", snap.SecurityContext)
	}
	cmdRes, err := env.svc.ExecCommand(ctx, actor, site.ID, cmdexec.ExecRequest{
		Cmd: "echo NOONE_INLINE_OK",
		Cwd: phpApacheWebRoot,
	})
	if err != nil || cmdRes.ExitCode != 0 || !strings.Contains(cmdRes.Stdout, "NOONE_INLINE_OK") {
		t.Fatalf("ExecCommand over inline stateless bootstrap failed: res=%+v err=%v", cmdRes, err)
	}
}

func runPHPEdgeAPCuSharedCache(t *testing.T, ctx context.Context, target phpMatrixTarget) {
	t.Helper()
	ctr := startPHPMatrixContainer(t, ctx, target, phpMatrixContainerSpec{
		webRoot: phpApacheWebRoot,
		files: []testcontainers.ContainerFile{
			{
				Reader:            strings.NewReader(phpMatrixBusinessPage),
				ContainerFilePath: phpApacheWebRoot + "/" + phpMatrixBusinessName,
				FileMode:          0o644,
			},
		},
		extraOpts: []testcontainers.ContainerCustomizer{
			testcontainers.WithEnv(map[string]string{
				"WEB_DOCUMENT_ROOT": phpApacheWebRoot,
			}),
		},
	})

	env := newTestEnv(t)
	actor := app.AdminActor()
	tp := phpMatrixTrafficProfile("php-edge-apcu", "php-edge-apcu")
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:           "PHP 8.3 APCu",
		Runtime:        "php",
		TrafficProfile: tp,
	})
	if err != nil {
		t.Fatalf("CreateSite(apcu): %v", err)
	}
	gen := generatePHPMatrixScript(t, ctx, env.svc, site.ID, "standalone")
	remote := ctr.writeFile(t, ctx, "noone-apcu.php", gen.Content)
	defer ctr.removeFile(remote)

	endpoint := ctr.baseURL + "/noone-apcu.php"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite(apcu): %v", err)
	}
	connRes, err := env.svc.ConnectSite(ctx, actor, site.ID)
	if err != nil {
		t.Fatalf("ConnectSite(apcu): %v\n%s", err, ctr.diagnostics())
	}
	if !connRes.AutoCollected || connRes.InitialSnapshot == nil {
		t.Fatalf("ConnectSite(apcu) did not auto-collect diagnostics: runtime=%q auto=%v err=%q %s\n%s",
			connRes.RuntimeReported, connRes.AutoCollected, connRes.AutoCollectErr, diagnosticRunDetail(t, ctx, env, site.ID), ctr.diagnostics())
	}
	storedSite, err := env.svc.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSite(apcu): %v", err)
	}
	if storedSite.Capabilities == nil || storedSite.Capabilities.Capabilities.LocalCacheStore != "apcu" {
		t.Fatalf("expected handshake local_cache_store=apcu, got %+v", storedSite.Capabilities)
	}
	var snap diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(connRes.InitialSnapshot.BodyJSON), &snap); err != nil {
		t.Fatalf("unmarshal snapshot(apcu): %v", err)
	}
	if snap.Runtime.Details == nil || snap.Runtime.Details.PHP == nil || snap.Runtime.Details.PHP.APCu == nil || !snap.Runtime.Details.PHP.APCu.Enabled {
		t.Fatalf("expected diag details.php.apcu.enabled=true, got %+v", snap.Runtime.Details)
	}
	if snap.Capabilities.SharedMemory == nil || *snap.Capabilities.SharedMemory != "apcu" {
		t.Fatalf("expected diag capabilities.shared_memory=apcu, got %+v", snap.Capabilities.SharedMemory)
	}

	// Exercise all 6 builtin plugins and assert full APCu cache lifecycle (cached -> unload -> reload -> exec).
	assertPHPMatrixPluginDispatch(t, ctx, env, actor, site.ID, target.expectedPluginVariants)
	assertPHPMatrixFSManagerAllActions(t, ctx, env, actor, site.ID, target)
	assertPHPMatrixCmdExecAllActions(t, ctx, env, actor, site.ID, target)
	assertPHPMatrixPortScanAllActions(t, ctx, env, actor, site.ID, target.portScanTargetPort)
	assertPHPMatrixProcNetAllModes(t, ctx, env, actor, site.ID, target)
	assertPHPMatrixHTTPRepeaterAllActions(t, ctx, env, actor, site.ID, target)
	assertPHPMatrixDBManagerAllActions(t, ctx, env, actor, site.ID)
	assertPHPMatrixDBInspector(t, ctx, env, actor, site.ID)
	assertPHPMatrixArchivePack(t, ctx, env, actor, site.ID, target)
	assertPHPMatrixReconAllActions(t, ctx, env, actor, site.ID)
	assertPHPMatrixPluginLifecycle(t, ctx, env, actor, site.ID, target)
}
