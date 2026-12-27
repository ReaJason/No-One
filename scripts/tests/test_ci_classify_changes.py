import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).resolve().parent.parent / "ci_classify_changes.py"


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
        self.assertEqual(json.loads(out["e2e_projects"]), ["chromium"])

    def test_test_workflow_desktop_shell_and_screenshot_triggers_cross_os_and_xorg(self):
        out = run_classifier(
            ["--workflow", "test", "--event-name", "push"],
            ["cmd/noone-desktop/main.go", "plugins/java/DesktopScreenshotPlugin.java"],
        )
        self.assertEqual(out["desktop_cross_os"], "true")
        self.assertEqual(out["xorg_screenshot"], "true")
        self.assertEqual(len(json.loads(out["go_matrix"])), 4)
        self.assertEqual(json.loads(out["e2e_projects"]), ["chromium", "webkit"])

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

    def test_test_workflow_schedule_enables_all_and_fuzz(self):
        out = run_classifier(["--workflow", "test", "--event-name", "schedule"])
        self.assertEqual(out["code"], "true")
        self.assertEqual(out["desktop_cross_os"], "true")
        self.assertEqual(out["javagen"], "true")
        self.assertEqual(out["xorg_screenshot"], "true")
        self.assertEqual(out["fuzz"], "true")
        self.assertEqual(len(json.loads(out["go_matrix"])), 4)
        self.assertEqual(json.loads(out["e2e_projects"]), ["chromium", "webkit"])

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


if __name__ == "__main__":
    unittest.main()
