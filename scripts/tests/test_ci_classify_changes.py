from __future__ import annotations

import importlib.util
import json
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).resolve().parent.parent / "ci_classify_changes.py"
REPO_ROOT = SCRIPT.parent.parent


def load_classifier_module():
    spec = importlib.util.spec_from_file_location("ci_classify_changes", SCRIPT)
    assert spec is not None and spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


def run_classifier(args: list[str], paths: list[str] | None = None) -> dict[str, str]:
    with tempfile.NamedTemporaryFile("r+", encoding="utf-8", delete=True) as out_file:
        proc = subprocess.run(
            [sys.executable, "-I", str(SCRIPT), *args, "--github-output", out_file.name],
            input="\n".join(paths or []),
            text=True,
            capture_output=True,
            check=True,
        )
        out_file.seek(0)
        parsed: dict[str, str] = {}
        for line in out_file.read().splitlines():
            key, val = line.split("=", 1)
            parsed[key] = val
        assert proc.returncode == 0
        return parsed


class TestCIClassifyChanges(unittest.TestCase):
    def test_test_workflow_docs_only(self):
        out = run_classifier(
            ["--workflow", "test", "--event-name", "push"],
            ["README.md", "docs/subsystems/packaging-lab.md"],
        )
        self.assertEqual(out["docs_only"], "true")
        self.assertEqual(out["code"], "false")
        self.assertEqual(out["javagen"], "false")
        self.assertEqual(out["xorg_screenshot"], "false")
        self.assertEqual(out["fuzz"], "false")
        self.assertEqual(json.loads(out["go_matrix"]), [])
        self.assertEqual(json.loads(out["e2e_projects"]), [])
        self.assertEqual(json.loads(out["e2e_headless_matrix"]), [])

    def test_test_workflow_docs_only_pull_request(self):
        out = run_classifier(
            ["--workflow", "test", "--event-name", "pull_request"],
            ["README.md"],
        )
        self.assertEqual(out["docs_only"], "true")
        self.assertEqual(out["code"], "false")
        self.assertEqual(out["javagen"], "false")
        self.assertEqual(out["xorg_screenshot"], "false")
        self.assertEqual(out["fuzz"], "false")
        self.assertEqual(json.loads(out["go_matrix"]), [])
        self.assertEqual(json.loads(out["e2e_projects"]), [])
        self.assertEqual(json.loads(out["e2e_headless_matrix"]), [])

    def test_test_workflow_frontend_only_runs_fast_linux_tier(self):
        out = run_classifier(
            ["--workflow", "test", "--event-name", "pull_request"],
            ["frontend/src/App.tsx", "frontend/src/i18n/zh.ts"],
        )
        self.assertEqual(out["docs_only"], "false")
        self.assertEqual(out["code"], "true")
        self.assertEqual(out["desktop_cross_os"], "false")
        self.assertEqual(out["javagen"], "false")
        self.assertEqual(out["xorg_screenshot"], "false")
        self.assertEqual(out["fuzz"], "false")
        self.assertEqual(len(json.loads(out["go_matrix"])), 2)
        self.assertEqual(json.loads(out["e2e_projects"]), ["chromium", "webkit"])
        self.assertEqual(
            json.loads(out["e2e_headless_matrix"]),
            [
                {"project": "chromium", "shard": 1, "shard_total": 1},
                {"project": "webkit", "shard": 1, "shard_total": 2},
                {"project": "webkit", "shard": 2, "shard_total": 2},
            ],
        )

    def test_test_workflow_desktop_shell_and_screenshot_triggers_cross_os_and_xorg(self):
        out = run_classifier(
            ["--workflow", "test", "--event-name", "push"],
            ["cmd/noone-desktop/main.go", "plugins/java/DesktopScreenshotPlugin.java"],
        )
        self.assertEqual(out["desktop_cross_os"], "true")
        self.assertEqual(out["xorg_screenshot"], "true")
        self.assertEqual(len(json.loads(out["go_matrix"])), 4)
        self.assertEqual(json.loads(out["e2e_projects"]), ["chromium", "webkit"])
        self.assertEqual(
            json.loads(out["e2e_headless_matrix"]),
            [
                {"project": "chromium", "shard": 1, "shard_total": 1},
                {"project": "webkit", "shard": 1, "shard_total": 2},
                {"project": "webkit", "shard": 2, "shard_total": 2},
            ],
        )

    def test_test_workflow_native_helper_and_java_code_exec_triggers_cross_os(self):
        for path in (
            "native/helper/helper_windows.c",
            "plugins/java_code_exec/java/JavaCodeExecJnaAdapterPlugin.java",
            "internal/javaexec/javaexec.go",
            "scripts/build-native-helper.sh",
        ):
            out = run_classifier(["--workflow", "test", "--event-name", "pull_request"], [path])
            self.assertEqual(out["desktop_cross_os"], "true", path)
            self.assertEqual(len(json.loads(out["go_matrix"])), 4, path)
        interop = run_classifier(
            ["--workflow", "interop-lab", "--event-name", "pull_request"],
            ["native/helper/helper_posix.c"],
        )
        self.assertEqual(interop["run_interop"], "true")
        self.assertEqual(interop["run_lab_integration"], "true")

    def test_dotnet_code_exec_paths_trigger_cross_os_and_dotnet_matrix(self):
        for path in (
            "plugins/dotnet_assembly/dotnet/DotNetAssemblyPlugin.cs",
            "plugins/dotnet_snippet/dotnet/DotNetSnippetPlugin.cs",
            "plugins/dotnet_interop/dotnet/DotNetInteropPlugin.cs",
            "plugins/dotnet_bundle/dotnet/DotNetBundlePlugin.cs",
            "plugins/dotnet_shared/DotNetExecCommon.cs",
            "internal/dotnetexec/dotnetexec.go",
        ):
            test_out = run_classifier(["--workflow", "test", "--event-name", "pull_request"], [path])
            self.assertEqual(test_out["desktop_cross_os"], "true", path)
            self.assertEqual(len(json.loads(test_out["go_matrix"])), 4, path)

            interop_out = run_classifier(
                ["--workflow", "interop-lab", "--event-name", "pull_request"],
                [path],
            )
            self.assertEqual(interop_out["run_interop"], "true", path)
            self.assertEqual(interop_out["run_dotnet_matrix"], "true", path)
            self.assertEqual(interop_out["run_java_matrix"], "false", path)

        matrix_test = run_classifier(
            ["--workflow", "interop-lab", "--event-name", "push"],
            ["tests/integration/dotnet_code_exec_integration_test.go"],
        )
        self.assertEqual(matrix_test["run_dotnet_matrix"], "true")
        self.assertEqual(matrix_test["run_interop"], "false")
        self.assertEqual(matrix_test["need_javagen_stage"], "false")

        for extra_path in (
            "plugins/dotnet_native_helper/dotnet/DotNetNativeHelperPlugin.cs",
            "scripts/build-roslyn-pack.sh",
        ):
            extra_out = run_classifier(
                ["--workflow", "interop-lab", "--event-name", "pull_request"],
                [extra_path],
            )
            self.assertEqual(extra_out["run_interop"], "true", extra_path)
            self.assertEqual(extra_out["run_dotnet_matrix"], "true", extra_path)
            self.assertEqual(extra_out["run_java_matrix"], "false", extra_path)

    def test_test_workflow_schedule_enables_all_and_fuzz(self):
        out = run_classifier(["--workflow", "test", "--event-name", "schedule"])
        self.assertEqual(out["code"], "true")
        self.assertEqual(out["desktop_cross_os"], "true")
        self.assertEqual(out["javagen"], "true")
        self.assertEqual(out["xorg_screenshot"], "true")
        self.assertEqual(out["fuzz"], "true")
        self.assertEqual(len(json.loads(out["go_matrix"])), 4)
        self.assertEqual(json.loads(out["e2e_projects"]), ["chromium", "webkit"])
        self.assertEqual(
            json.loads(out["e2e_headless_matrix"]),
            [
                {"project": "chromium", "shard": 1, "shard_total": 1},
                {"project": "webkit", "shard": 1, "shard_total": 2},
                {"project": "webkit", "shard": 2, "shard_total": 2},
            ],
        )

    def test_test_workflow_dispatch_modes_emit_expected_e2e_headless_matrix(self):
        default_dispatch = run_classifier(
            [
                "--workflow",
                "test",
                "--event-name",
                "workflow_dispatch",
                "--full-regression",
                "false",
            ]
        )
        self.assertEqual(json.loads(default_dispatch["e2e_projects"]), ["chromium"])
        self.assertEqual(
            json.loads(default_dispatch["e2e_headless_matrix"]),
            [{"project": "chromium", "shard": 1, "shard_total": 1}],
        )

        full_dispatch = run_classifier(
            [
                "--workflow",
                "test",
                "--event-name",
                "workflow_dispatch",
                "--full-regression",
                "true",
            ]
        )
        self.assertEqual(json.loads(full_dispatch["e2e_projects"]), ["chromium", "webkit"])
        self.assertEqual(
            json.loads(full_dispatch["e2e_headless_matrix"]),
            [
                {"project": "chromium", "shard": 1, "shard_total": 1},
                {"project": "webkit", "shard": 1, "shard_total": 2},
                {"project": "webkit", "shard": 2, "shard_total": 2},
            ],
        )

    def test_interop_lab_skips_frontend_and_headless_specs(self):
        out = run_classifier(
            ["--workflow", "interop-lab", "--event-name", "push"],
            ["frontend/src/App.tsx", "e2e/tests/groups.spec.ts", "docs/README.md"],
        )
        for key in (
            "run_interop",
            "need_javagen_stage",
            "run_lab_integration",
            "run_lab_e2e",
            "run_db_matrix",
            "run_nginx_matrix",
            "run_java_matrix",
            "run_node_matrix",
            "run_dotnet_matrix",
            "run_php_matrix",
        ):
            self.assertEqual(out[key], "false", key)

    def test_interop_lab_pull_request_skips_docs_and_frontend_individually(self):
        for path in ("README.md", "frontend/src/App.tsx"):
            out = run_classifier(
                ["--workflow", "interop-lab", "--event-name", "pull_request"],
                [path],
            )
            for key in (
                "run_interop",
                "need_javagen_stage",
                "run_lab_integration",
                "run_lab_e2e",
                "run_db_matrix",
                "run_nginx_matrix",
                "run_java_matrix",
                "run_node_matrix",
                "run_dotnet_matrix",
                "run_php_matrix",
            ):
                self.assertEqual(out[key], "false", f"{path}: {key}")
            self.assertEqual(json.loads(out["lab_e2e_projects"]), [], path)

    def test_interop_lab_normal_backend_go_skips_heavy_optional_matrices(self):
        out = run_classifier(
            ["--workflow", "interop-lab", "--event-name", "push"],
            ["internal/webapi/routes.go"],
        )
        self.assertEqual(out["run_interop"], "true")
        self.assertEqual(out["run_lab_integration"], "true")
        self.assertEqual(out["run_lab_e2e"], "true")
        self.assertEqual(out["need_javagen_stage"], "true")
        self.assertEqual(json.loads(out["lab_e2e_projects"]), ["chromium"])
        self.assertEqual(out["run_db_matrix"], "false")
        self.assertEqual(out["run_nginx_matrix"], "false")
        self.assertEqual(out["run_java_matrix"], "false")
        self.assertEqual(out["run_node_matrix"], "false")
        self.assertEqual(out["run_dotnet_matrix"], "false")
        self.assertEqual(out["run_php_matrix"], "false")

    def test_interop_lab_java_inspector_triggers_java_matrix(self):
        for path in (
            "plugins/java_inspector/java/JavaInspectorThreadsPlugin.java",
            "plugins/memory_dump/java/MemoryDumpPlugin.java",
            "internal/javainspector/javainspector.go",
        ):
            out = run_classifier(
                ["--workflow", "interop-lab", "--event-name", "pull_request"],
                [path],
            )
            self.assertEqual(out["run_interop"], "true", path)
            self.assertEqual(out["run_java_matrix"], "true", path)
            self.assertEqual(out["need_javagen_stage"], "true", path)

    def test_interop_lab_java_container_and_linux_priv_audit_trigger_java_matrix(self):
        for path in (
            "plugins/java_container/java/JavaRpcContainerPlugin.java",
            "plugins/linux_priv_audit/java/LinuxPrivAuditPlugin.java",
            "plugins/java_code_exec/java/JavaCodeExecFfmAdapterPlugin.java",
            "plugins/priv_core/java/PrivCorePlugin.java",
            "internal/linuxaudit/linuxaudit.go",
        ):
            out = run_classifier(
                ["--workflow", "interop-lab", "--event-name", "pull_request"],
                [path],
            )
            self.assertEqual(out["run_interop"], "true", path)
            self.assertEqual(out["run_java_matrix"], "true", path)
            self.assertEqual(out["need_javagen_stage"], "true", path)

    def test_interop_lab_java_matrix_helpers_vs_lab_integration_tests(self):
        for path in (
            "tests/integration/java_container_matrix_helpers_test.go",
            "tests/integration/java_plugin_matrix_helpers_test.go",
            "tests/integration/java_extended_matrix_helpers_test.go",
            "tests/integration/java_extended_matrix_integration_test.go",
            "tests/integration/testdata/java_extended_matrix/GrpcFixture.java",
        ):
            out = run_classifier(
                ["--workflow", "interop-lab", "--event-name", "pull_request"],
                [path],
            )
            self.assertEqual(out["run_java_matrix"], "true", path)
            self.assertEqual(out["run_lab_integration"], "false", path)
            self.assertEqual(out["run_interop"], "false", path)
            self.assertEqual(out["need_javagen_stage"], "true", path)

        for path in (
            "tests/integration/java_code_exec_integration_test.go",
            "tests/integration/pty_mux_integration_test.go",
        ):
            out = run_classifier(
                ["--workflow", "interop-lab", "--event-name", "pull_request"],
                [path],
            )
            self.assertEqual(out["run_lab_integration"], "true", path)
            self.assertEqual(out["run_interop"], "true", path)
            self.assertEqual(out["run_java_matrix"], "false", path)

    def test_interop_lab_php_connector_triggers_php_matrix_only(self):
        out = run_classifier(
            ["--workflow", "interop-lab", "--event-name", "pull_request"],
            ["connectors/php/connector.php"],
        )
        self.assertEqual(out["run_interop"], "true")
        self.assertEqual(out["run_db_matrix"], "true")
        self.assertEqual(out["run_nginx_matrix"], "true")
        self.assertEqual(out["run_php_matrix"], "true")
        self.assertEqual(out["run_java_matrix"], "false")
        self.assertEqual(out["run_node_matrix"], "false")
        self.assertEqual(out["run_dotnet_matrix"], "false")

    def test_interop_lab_shared_matrix_helper_triggers_all_four_matrices(self):
        out = run_classifier(
            ["--workflow", "interop-lab", "--event-name", "push"],
            ["tests/integration/http_download_matrix_helpers_test.go"],
        )
        self.assertEqual(out["run_interop"], "false")
        self.assertEqual(out["run_java_matrix"], "true")
        self.assertEqual(out["run_node_matrix"], "true")
        self.assertEqual(out["run_dotnet_matrix"], "true")
        self.assertEqual(out["run_php_matrix"], "true")
        self.assertEqual(out["need_javagen_stage"], "true")

    def test_interop_lab_single_nginx_test_triggers_nginx_only(self):
        out = run_classifier(
            ["--workflow", "interop-lab", "--event-name", "push"],
            ["tests/integration/nginx_proxy_scenarios_integration_test.go"],
        )
        self.assertEqual(out["run_nginx_matrix"], "true")
        self.assertEqual(out["run_interop"], "false")
        self.assertEqual(out["need_javagen_stage"], "false")
        self.assertEqual(out["run_db_matrix"], "false")

    def test_interop_lab_schedule_and_selective_dispatch(self):
        sched = run_classifier(["--workflow", "interop-lab", "--event-name", "schedule"])
        self.assertEqual(sched["run_java_matrix"], "true")
        self.assertEqual(sched["run_node_matrix"], "true")
        self.assertEqual(sched["run_dotnet_matrix"], "true")
        self.assertEqual(sched["run_php_matrix"], "true")
        self.assertEqual(json.loads(sched["lab_e2e_projects"]), ["chromium", "webkit"])

        selective = run_classifier(
            [
                "--workflow",
                "interop-lab",
                "--event-name",
                "workflow_dispatch",
                "--run-all-matrices",
                "false",
                "--run-core-lab",
                "false",
                "--run-php-matrix",
                "true",
            ]
        )
        self.assertEqual(selective["run_php_matrix"], "true")
        self.assertEqual(selective["run_interop"], "false")
        self.assertEqual(selective["need_javagen_stage"], "false")
        self.assertEqual(selective["run_java_matrix"], "false")

    def test_all_code_fallback_on_empty_push(self):
        out = run_classifier(["--workflow", "test", "--event-name", "push"], [])
        self.assertEqual(out["code"], "true")
        self.assertEqual(out["desktop_cross_os"], "true")
        self.assertEqual(out["javagen"], "true")

    def test_test_workflow_non_javagen_script_runs_linux_go_tier(self):
        out = run_classifier(
            ["--workflow", "test", "--event-name", "pull_request"],
            ["scripts/with_lab_lock.py"],
        )
        self.assertEqual(out["docs_only"], "false")
        self.assertEqual(out["code"], "true")
        self.assertEqual(out["desktop_cross_os"], "false")
        self.assertEqual(out["javagen"], "false")
        self.assertEqual(out["xorg_screenshot"], "false")
        self.assertEqual(out["fuzz"], "false")
        self.assertEqual(len(json.loads(out["go_matrix"])), 2)
        self.assertEqual(json.loads(out["e2e_projects"]), ["chromium"])
        self.assertEqual(
            json.loads(out["e2e_headless_matrix"]),
            [{"project": "chromium", "shard": 1, "shard_total": 1}],
        )

    def test_e2e_helpers_triggers_webkit_and_interop_core(self):
        test_out = run_classifier(
            ["--workflow", "test", "--event-name", "pull_request"],
            ["e2e/tests/helpers/server.ts"],
        )
        self.assertEqual(test_out["docs_only"], "false")
        self.assertEqual(test_out["code"], "true")
        self.assertEqual(test_out["desktop_cross_os"], "false")
        self.assertEqual(json.loads(test_out["e2e_projects"]), ["chromium", "webkit"])
        self.assertEqual(
            json.loads(test_out["e2e_headless_matrix"]),
            [
                {"project": "chromium", "shard": 1, "shard_total": 1},
                {"project": "webkit", "shard": 1, "shard_total": 2},
                {"project": "webkit", "shard": 2, "shard_total": 2},
            ],
        )

        interop_out = run_classifier(
            ["--workflow", "interop-lab", "--event-name", "pull_request"],
            ["e2e/tests/helpers/server.ts"],
        )
        self.assertEqual(interop_out["run_interop"], "true")
        self.assertEqual(interop_out["need_javagen_stage"], "true")
        self.assertEqual(interop_out["run_lab_integration"], "true")
        self.assertEqual(interop_out["run_lab_e2e"], "true")

    def test_setup_playwright_browser_action_triggers_all_playwright_jobs(self):
        action_path = ".github/actions/setup-playwright-browser/action.yml"
        test_out = run_classifier(
            ["--workflow", "test", "--event-name", "pull_request"],
            [action_path],
        )
        self.assertEqual(test_out["desktop_cross_os"], "true")
        self.assertEqual(test_out["xorg_screenshot"], "true")
        self.assertEqual(
            json.loads(test_out["e2e_headless_matrix"]),
            [
                {"project": "chromium", "shard": 1, "shard_total": 1},
                {"project": "webkit", "shard": 1, "shard_total": 2},
                {"project": "webkit", "shard": 2, "shard_total": 2},
            ],
        )

        interop_out = run_classifier(
            ["--workflow", "interop-lab", "--event-name", "pull_request"],
            [action_path],
        )
        self.assertEqual(interop_out["run_lab_e2e"], "true")
        self.assertEqual(json.loads(interop_out["lab_e2e_projects"]), ["chromium"])

    def test_javagen_ui_spec_triggers_javagen_and_skips_interop_lab(self):
        test_out = run_classifier(
            ["--workflow", "test", "--event-name", "pull_request"],
            ["e2e/tests/javagen-ui.spec.ts"],
        )
        self.assertEqual(test_out["docs_only"], "false")
        self.assertEqual(test_out["code"], "true")
        self.assertEqual(test_out["javagen"], "true")
        self.assertEqual(test_out["desktop_cross_os"], "false")
        self.assertEqual(json.loads(test_out["e2e_projects"]), ["chromium"])
        self.assertEqual(
            json.loads(test_out["e2e_headless_matrix"]),
            [{"project": "chromium", "shard": 1, "shard_total": 1}],
        )

        interop_out = run_classifier(
            ["--workflow", "interop-lab", "--event-name", "pull_request"],
            ["e2e/tests/javagen-ui.spec.ts"],
        )
        self.assertEqual(interop_out["run_interop"], "false")
        self.assertEqual(interop_out["run_lab_e2e"], "false")

    def test_configured_path_constants_exist_in_repo(self):
        classifier = load_classifier_module()

        dir_prefix_constants = (
            "DESKTOP_CROSS_OS_PREFIXES",
            "WEBKIT_E2E_PREFIXES",
            "JAVAGEN_PREFIXES",
            "XORG_SCREENSHOT_PREFIXES",
            "INTEROP_CORE_PREFIXES",
        )
        for const_name in dir_prefix_constants:
            prefixes = getattr(classifier, const_name)
            for prefix in prefixes:
                self.assertTrue(
                    prefix.endswith("/"),
                    f"{const_name} entry {prefix!r} must end with '/'",
                )
                target = REPO_ROOT / prefix.rstrip("/")
                self.assertTrue(
                    target.is_dir(),
                    f"{const_name} entry {prefix!r} does not resolve to an existing directory ({target})",
                )

        exact_path_constants = (
            "DOC_EXACT_PATHS",
            "SHARED_MATRIX_HELPERS",
            "DESKTOP_CROSS_OS_EXACT",
            "WEBKIT_E2E_EXACT",
            "JAVAGEN_EXACT",
            "XORG_SCREENSHOT_EXACT",
            "INTEROP_CORE_EXACT",
        )
        for const_name in exact_path_constants:
            paths = getattr(classifier, const_name)
            for rel_path in paths:
                target = REPO_ROOT / rel_path
                self.assertTrue(
                    target.is_file(),
                    f"{const_name} entry {rel_path!r} does not resolve to an existing file ({target})",
                )

    def test_isolated_single_file_checkout_runs_under_python_dash_i(self):
        with tempfile.TemporaryDirectory(prefix="ci-classify-isolated-") as temp_dir:
            isolated_script = Path(temp_dir) / "ci_classify_changes.py"
            shutil.copyfile(SCRIPT, isolated_script)
            out_file = Path(temp_dir) / "github_output.txt"
            proc = subprocess.run(
                [
                    sys.executable,
                    "-I",
                    str(isolated_script),
                    "--workflow",
                    "interop-lab",
                    "--event-name",
                    "pull_request",
                    "--github-output",
                    str(out_file),
                ],
                input="connectors/php/connector.php\n",
                text=True,
                capture_output=True,
                check=True,
                timeout=30,
            )
            self.assertEqual(proc.returncode, 0)
            parsed = dict(line.split("=", 1) for line in out_file.read_text(encoding="utf-8").splitlines())
            self.assertEqual(parsed["run_php_matrix"], "true")
            self.assertEqual(parsed["run_java_matrix"], "false")

    def test_classify_interop_lab_with_typed_options(self):
        classifier = load_classifier_module()
        out = classifier.classify_interop_lab(
            "workflow_dispatch",
            [],
            classifier.InteropLabOptions(run_core_lab=False, run_java_matrix=True),
        )
        self.assertEqual(out["run_interop"], "false")
        self.assertEqual(out["run_java_matrix"], "true")
        self.assertEqual(out["need_javagen_stage"], "true")
        self.assertEqual(json.loads(out["lab_e2e_projects"]), [])

    def test_future_annotations_enabled_for_python_39_compatibility(self):
        classifier = load_classifier_module()
        self.assertTrue(hasattr(classifier, "annotations"))
        self.assertIsInstance(classifier.classify_interop_lab.__annotations__["options"], str)


if __name__ == "__main__":
    unittest.main()
