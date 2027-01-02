from __future__ import annotations

import contextlib
import importlib.util
import io
from pathlib import Path
import sys
import unittest

SCRIPT = Path(__file__).resolve().parent.parent / "check_turn.py"
REPO_ROOT = Path(__file__).resolve().parents[3]


def load_check_turn_module():
    spec = importlib.util.spec_from_file_location("check_turn", SCRIPT)
    assert spec is not None and spec.loader is not None
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


class TestCheckTurnPlanning(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.mod = load_check_turn_module()

    def test_zero_changed_files_plans_nothing(self):
        tasks = self.mod.plan_tasks(REPO_ROOT, [])
        self.assertEqual(tasks, [])

    def test_docs_only_change_exits_cleanly_as_noop(self):
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            rc = self.mod.main(["README.md"])
        self.assertEqual(rc, 0)
        self.assertIn("no affected checks", buf.getvalue())

    def test_parse_porcelain_z_handles_modified_untracked_and_renamed(self):
        payload = (
            b" M internal/app/app.go\x00"
            b"?? tests/scripts/check_turn.py\x00"
            b"R  internal/new/foo.go\x00internal/old/foo.go\x00"
        )
        paths = self.mod.parse_porcelain_z(payload)
        self.assertEqual(
            paths,
            [
                "internal/app/app.go",
                "tests/scripts/check_turn.py",
                "internal/new/foo.go",
                "internal/old/foo.go",
            ],
        )

    def test_go_and_asset_changes_plan_scoped_fmt_test_lint_and_guardrails(self):
        existing = {
            "internal/webapi/webapi.go",
            "runtimes/connectors/node/NoOneConnector.js",
            "tests/interop/interop_test.go",
            "tests/integration/matrix_test.go",
        }
        go_dirs = {
            "internal/webapi",
            "internal/guardrails",
            "tests/interop",
            "tests/integration",
        }
        tasks = self.mod.plan_tasks(
            REPO_ROOT,
            [
                "internal/webapi/webapi.go",
                "internal/webapi/deleted_old.go",
                "runtimes/connectors/node/NoOneConnector.js",
                "tests/interop/interop_test.go",
                "tests/integration/matrix_test.go",
            ],
            existing_files=existing,
            existing_go_dirs=go_dirs,
            golangci_lint_bin="golangci-lint",
        )
        by_name = {t.name: t for t in tasks}
        self.assertEqual(
            by_name["go-fmt"].cmd,
            [
                "golangci-lint",
                "fmt",
                "--diff",
                "internal/webapi/webapi.go",
                "tests/integration/matrix_test.go",
                "tests/interop/interop_test.go",
            ],
        )
        self.assertEqual(
            by_name["go-test"].cmd,
            ["go", "test", "-short", "./internal/guardrails", "./internal/webapi"],
        )
        self.assertEqual(
            by_name["go-test-interop"].cmd,
            ["go", "test", "-short", "-tags=interop", "./tests/interop"],
        )
        self.assertIn("-run", by_name["go-test-integration-matrix"].cmd)
        self.assertEqual(
            by_name["go-lint"].cmd,
            [
                "golangci-lint",
                "run",
                "--new-from-rev=HEAD",
                "./internal/guardrails",
                "./internal/webapi",
                "./tests/integration",
            ],
        )
        self.assertEqual(
            by_name["go-lint-interop"].cmd,
            [
                "golangci-lint",
                "run",
                "--build-tags=interop",
                "--new-from-rev=HEAD",
                "./tests/interop",
            ],
        )

    def test_frontend_component_skips_vite_build_and_scopes_tests_and_i18n(self):
        existing = {
            "frontend/src/lib/opsec.ts",
            "frontend/src/lib/opsec.test.ts",
            "frontend/src/components/MCPView.tsx",
        }
        tasks = self.mod.plan_tasks(
            REPO_ROOT,
            [
                "frontend/src/lib/opsec.ts",
                "frontend/src/components/MCPView.tsx",
            ],
            existing_files=existing,
            i18n_supports_files=True,
        )
        by_name = {t.name: t for t in tasks}
        self.assertNotIn("frontend-build", by_name)
        self.assertEqual(
            by_name["frontend-fmt"].cmd,
            ["./node_modules/.bin/oxfmt", "--check", "src/components/MCPView.tsx", "src/lib/opsec.ts"],
        )
        self.assertEqual(
            by_name["frontend-test"].cmd,
            ["node", "--test", "src/lib/opsec.test.ts"],
        )
        self.assertEqual(
            by_name["frontend-i18n"].cmd,
            [
                "node",
                "scripts/check-i18n.mjs",
                "--files",
                "src/components/MCPView.tsx",
                "src/lib/opsec.ts",
            ],
        )

    def test_frontend_css_and_api_trigger_vite_build_and_full_tests(self):
        existing = {
            "frontend/src/api.ts",
            "frontend/src/index.css",
            "frontend/src/lib/i18n/en.ts",
        }
        tasks = self.mod.plan_tasks(
            REPO_ROOT,
            [
                "frontend/src/api.ts",
                "frontend/src/index.css",
                "frontend/src/lib/i18n/en.ts",
            ],
            existing_files=existing,
            i18n_supports_files=True,
        )
        by_name = {t.name: t for t in tasks}
        self.assertEqual(by_name["frontend-build"].cmd, ["./node_modules/.bin/vite", "build"])
        self.assertEqual(by_name["frontend-test"].cmd, ["node", "--test", "src/**/*.test.ts"])
        self.assertEqual(by_name["frontend-i18n"].cmd, ["node", "scripts/check-i18n.mjs"])

    def test_e2e_shell_and_python_script_mapping(self):
        existing = {
            "tests/e2e/tests/groups.spec.ts",
            "packaging/scripts/ci-apt-install.sh",
            ".githooks/pre-commit",
            "tests/scripts/check_turn.py",
            "tests/scripts/tests/test_ci_apt_install.py",
            "tests/scripts/tests/test_check_turn.py",
        }
        tasks = self.mod.plan_tasks(
            REPO_ROOT,
            [
                "tests/e2e/tests/groups.spec.ts",
                "packaging/scripts/ci-apt-install.sh",
                ".githooks/pre-commit",
                "tests/scripts/check_turn.py",
            ],
            existing_files=existing,
            python_bin="python3",
        )
        by_name = {t.name: t for t in tasks}
        self.assertEqual(
            by_name["e2e-fmt"].cmd,
            ["./node_modules/.bin/oxfmt", "--check", "tests/groups.spec.ts"],
        )
        self.assertEqual(by_name["e2e-typecheck"].cmd, ["./node_modules/.bin/tsc", "--noEmit"])
        self.assertEqual(
            by_name["shell-check"].cmd,
            ["bash", "-n", ".githooks/pre-commit", "packaging/scripts/ci-apt-install.sh"],
        )
        self.assertEqual(
            by_name["script-test"].cmd,
            [
                "python3",
                "-m",
                "unittest",
                "tests/scripts/tests/test_check_turn.py",
                "tests/scripts/tests/test_ci_apt_install.py",
            ],
        )


if __name__ == "__main__":
    unittest.main()
