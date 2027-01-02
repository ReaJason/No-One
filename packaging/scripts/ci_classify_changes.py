#!/usr/bin/env python3
"""Classify changed repository paths into GitHub Actions routing outputs."""

from __future__ import annotations

import argparse
from dataclasses import dataclass
import json
import sys
from pathlib import Path

GO_MATRIX_LINUX = [
    {"os": "ubuntu-latest", "part": "", "e2e_webkit": False},
    {"os": "ubuntu-latest", "part": "race", "e2e_webkit": False},
]

GO_MATRIX_ALL = GO_MATRIX_LINUX + [
    {"os": "macos-15-intel", "part": "", "e2e_webkit": True},
    {"os": "windows-latest", "part": "", "e2e_webkit": False},
]

E2E_HEADLESS_MATRIX_CHROMIUM = [
    {"project": "chromium", "shard": 1, "shard_total": 1},
]

E2E_HEADLESS_MATRIX_ALL = E2E_HEADLESS_MATRIX_CHROMIUM + [
    {"project": "webkit", "shard": 1, "shard_total": 2},
    {"project": "webkit", "shard": 2, "shard_total": 2},
]

DOC_EXACT_PATHS = {".gitignore", "LICENSE", "packaging/THIRD_PARTY_NOTICES"}

SHARED_MATRIX_HELPERS = {
    "tests/integration/http_download_matrix_helpers_test.go",
    "tests/integration/plugin_matrix_assertions_test.go",
    "tests/integration/recon_matrix_helpers_test.go",
}

DESKTOP_CROSS_OS_PREFIXES = (
    "cmd/",
    "runtimes/native/",
    "packaging/",
    "runtimes/plugins/java_code_exec/",
    "runtimes/plugins/dotnet_assembly/",
    "runtimes/plugins/dotnet_snippet/",
    "runtimes/plugins/dotnet_interop/",
    "runtimes/plugins/dotnet_bundle/",
    "runtimes/plugins/dotnet_shared/",
    "internal/javaexec/",
    "internal/dotnetexec/",
    "internal/update/",
    "internal/desktopscreenshot/",
    "internal/applog/",
    "internal/sqlitedb/",
)

DESKTOP_CROSS_OS_EXACT = {
    "mygo.json",
    "packaging/icon.png",
    "packaging/icon-dev.png",
    "packaging/scripts/build-macos.sh",
    "packaging/scripts/build-windows.sh",
    "packaging/scripts/build-linux.sh",
    "packaging/scripts/build-native-helper.sh",
    "tests/e2e/tests/webkit-compat.spec.ts",
    "go.mod",
    "go.sum",
    ".github/workflows/test.yml",
    ".github/actions/setup-playwright-browser/action.yml",
    "packaging/scripts/ci-apt-install.sh",
    "packaging/scripts/ci_classify_changes.py",
}

WEBKIT_E2E_PREFIXES = (
    "cmd/",
    "frontend/",
    "tests/e2e/tests/helpers/",
)

WEBKIT_E2E_EXACT = {
    "tests/e2e/tests/webkit-compat.spec.ts",
    "tests/e2e/playwright.headless.config.ts",
    ".github/workflows/test.yml",
    ".github/actions/setup-playwright-browser/action.yml",
    "packaging/scripts/ci-apt-install.sh",
    "packaging/scripts/ci_classify_changes.py",
}

JAVAGEN_PREFIXES = (
    "runtimes/javagen-cli/",
    "internal/javagen/",
    "internal/scriptgen/",
    "internal/builder/",
    "runtimes/connectors/java/",
    "tests/scripts/tests/",
)

JAVAGEN_EXACT = {
    "tests/e2e/tests/javagen-ui.spec.ts",
    "packaging/scripts/javagen_distribution.py",
    "packaging/scripts/build-javagen.sh",
    "packaging/scripts/ensure-dev-javagen.sh",
    "packaging/scripts/build-jre.sh",
    ".github/workflows/test.yml",
    "packaging/scripts/ci_classify_changes.py",
}

XORG_SCREENSHOT_PREFIXES = ("internal/desktopscreenshot/",)

XORG_SCREENSHOT_EXACT = {
    "tests/scripts/with-desktop-screenshot-xorg.sh",
    "tests/e2e/tests/desktop-screenshot.spec.ts",
    ".github/workflows/test.yml",
    ".github/actions/setup-playwright-browser/action.yml",
    "packaging/scripts/ci-apt-install.sh",
    "packaging/scripts/ci_classify_changes.py",
}

FUZZ_TRIGGER_PREFIXES = (
    "internal/comm/",
    "internal/pathguard/",
    "internal/netguard/",
    "internal/fsmanager/",
    "internal/httpdownload/",
    "internal/dbmanager/",
    "internal/diag/",
    "internal/httprepeater/",
    "internal/javaclass/",
    "internal/app/site_share",
)

JAVA_MATRIX_TEST_PREFIXES = (
    "tests/integration/java_container_matrix",
    "tests/integration/java_plugin_matrix",
    "tests/integration/tomcat_",
    "tests/integration/jetty_",
    "tests/integration/glassfish_",
    "tests/integration/wildfly_",
    "tests/integration/resin_",
    "tests/integration/geronimo_",
    "tests/integration/liberty_",
    "tests/integration/spring_",
    "tests/integration/java_extended_matrix",
    "tests/integration/ws_endpoint_",
    "tests/integration/testdata/spring_matrix/",
    "tests/integration/testdata/java_extended_matrix/",
)

DOTNET_MATRIX_TEST_PREFIXES = (
    "tests/integration/dotnet_aspnetcore_matrix",
    "tests/integration/dotnet_mono_matrix",
    "tests/integration/dotnet_matrix_helpers",
    "tests/integration/dotnet_plugin_matrix",
    "tests/integration/dotnet_code_exec",
    "tests/integration/testdata/dotnet_matrix/",
)

PHP_MATRIX_TEST_PREFIXES = (
    "tests/integration/php_",
    "tests/integration/http_download_php_",
)

NODE_MATRIX_TEST_PREFIXES = (
    "tests/integration/node_",
)

STANDALONE_MATRIX_TEST_PREFIXES = (
    JAVA_MATRIX_TEST_PREFIXES
    + DOTNET_MATRIX_TEST_PREFIXES
    + PHP_MATRIX_TEST_PREFIXES
    + NODE_MATRIX_TEST_PREFIXES
    + (
        "tests/integration/database_manager_",
        "tests/integration/nginx_proxy_",
        "tests/integration/weblogic_",
        "tests/integration/websphere_",
        "tests/integration/windows_iis_",
    )
)

INTEROP_CORE_PREFIXES = (
    "cmd/",
    "runtimes/connectors/",
    "runtimes/native/",
    "runtimes/plugins/",
    "internal/",
    "runtimes/javagen-cli/",
    "tests/lab/",
    "tests/interop/",
    "tests/e2e/tests/helpers/",
    "packaging/scripts/",
    "tests/scripts/",
)

INTEROP_CORE_EXACT = {
    "tests/e2e/tests/mvp.spec.ts",
    "tests/e2e/tests/javagen.spec.ts",
    "tests/e2e/playwright.config.ts",
    "go.mod",
    "go.sum",
    ".github/workflows/interop-lab.yml",
    ".github/actions/setup-playwright-browser/action.yml",
}

INTEROP_WORKFLOW_EXACT = {
    ".github/workflows/interop-lab.yml",
    "packaging/scripts/ci_classify_changes.py",
}

JAVA_MATRIX_PREFIXES = (
    "runtimes/connectors/java/",
    "runtimes/javagen-cli/",
    "internal/javagen/",
    "internal/javacontainer/",
    "internal/javainspector/",
    "internal/javaclass/",
    "internal/linuxaudit/",
) + JAVA_MATRIX_TEST_PREFIXES

NODE_MATRIX_PREFIXES = (
    "runtimes/connectors/node/",
) + NODE_MATRIX_TEST_PREFIXES

DOTNET_MATRIX_PREFIXES = (
    "runtimes/connectors/dotnet/",
    "runtimes/plugins/dotnet_shared/",
    "internal/dotnetgen/",
    "internal/dotnetcontainer/",
    "internal/dotnetexec/",
) + DOTNET_MATRIX_TEST_PREFIXES

DOTNET_MATRIX_EXACT = {"packaging/scripts/build-roslyn-pack.sh"}

PHP_MATRIX_PREFIXES = (
    "runtimes/connectors/php/",
) + PHP_MATRIX_TEST_PREFIXES

DB_MATRIX_PREFIXES = (
    "internal/dbmanager/",
    "runtimes/connectors/",
    "tests/integration/database_manager_",
)

NGINX_MATRIX_PREFIXES = (
    "internal/comm/",
    "internal/tunnelproxy/",
    "internal/builder/",
    "internal/scriptgen/",
    "runtimes/connectors/",
    "tests/integration/nginx_proxy_",
)


@dataclass(frozen=True)
class InteropLabOptions:
    all_code: bool = False
    run_all_matrices: bool = False
    run_core_lab: bool = True
    run_db_matrix: bool = False
    run_nginx_matrix: bool = False
    run_java_matrix: bool = False
    run_node_matrix: bool = False
    run_dotnet_matrix: bool = False
    run_php_matrix: bool = False


def normalize_paths(raw_paths: list[str]) -> list[str]:
    result: list[str] = []
    for raw in raw_paths:
        cleaned = raw.strip().replace("\\", "/")
        while cleaned.startswith("./"):
            cleaned = cleaned[2:]
        if cleaned:
            result.append(cleaned)
    return result


def parse_bool(value: str) -> bool:
    return value.strip().lower() in {"1", "true", "yes", "on"}


def fmt_bool(value: bool) -> str:
    return "true" if value else "false"


def fmt_json(value: object) -> str:
    return json.dumps(value, separators=(",", ":"))


def is_doc_only_path(path: str) -> bool:
    return path.startswith("docs/") or path.endswith(".md") or path in DOC_EXACT_PATHS


def matches_any(path: str, prefixes: tuple[str, ...], exact: set[str]) -> bool:
    return path in exact or path.startswith(prefixes)


def is_headless_only_e2e_path(path: str) -> bool:
    if path == "tests/e2e/playwright.headless.config.ts":
        return True
    if path.startswith("tests/e2e/tests/") and path.endswith(".spec.ts"):
        return path not in {"tests/e2e/tests/mvp.spec.ts", "tests/e2e/tests/javagen.spec.ts"}
    return False


def is_standalone_matrix_test_path(path: str) -> bool:
    return path in SHARED_MATRIX_HELPERS or path.startswith(STANDALONE_MATRIX_TEST_PREFIXES)


def classify_test(
    event_name: str,
    paths: list[str],
    *,
    all_code: bool = False,
    full_regression: bool = False,
) -> dict[str, str]:
    full_mode = event_name == "schedule" or (event_name == "workflow_dispatch" and full_regression)
    if full_mode:
        return {
            "docs_only": "false",
            "code": "true",
            "backend_code": "true",
            "frontend_code": "true",
            "desktop_cross_os": "true",
            "javagen": "true",
            "xorg_screenshot": "true",
            "fuzz": "true",
            "go_matrix": fmt_json(GO_MATRIX_ALL),
            "e2e_projects": fmt_json(["chromium", "webkit"]),
            "e2e_headless_matrix": fmt_json(E2E_HEADLESS_MATRIX_ALL),
        }

    if event_name == "workflow_dispatch":
        return {
            "docs_only": "false",
            "code": "true",
            "backend_code": "true",
            "frontend_code": "true",
            "desktop_cross_os": "false",
            "javagen": "true",
            "xorg_screenshot": "false",
            "fuzz": "false",
            "go_matrix": fmt_json(GO_MATRIX_LINUX),
            "e2e_projects": fmt_json(["chromium"]),
            "e2e_headless_matrix": fmt_json(E2E_HEADLESS_MATRIX_CHROMIUM),
        }

    if not all_code and not paths:
        all_code = True

    if not all_code and all(is_doc_only_path(p) for p in paths):
        return {
            "docs_only": "true",
            "code": "false",
            "backend_code": "false",
            "frontend_code": "false",
            "desktop_cross_os": "false",
            "javagen": "false",
            "xorg_screenshot": "false",
            "fuzz": "false",
            "go_matrix": fmt_json([]),
            "e2e_projects": fmt_json([]),
            "e2e_headless_matrix": fmt_json([]),
        }

    non_doc_paths = [p for p in paths if not is_doc_only_path(p)]

    desktop_cross_os = all_code or any(
        matches_any(p, DESKTOP_CROSS_OS_PREFIXES, DESKTOP_CROSS_OS_EXACT) for p in non_doc_paths
    )
    webkit_needed = all_code or any(
        matches_any(p, WEBKIT_E2E_PREFIXES, WEBKIT_E2E_EXACT) for p in non_doc_paths
    )
    javagen = all_code or any(
        matches_any(p, JAVAGEN_PREFIXES, JAVAGEN_EXACT) for p in non_doc_paths
    )
    xorg_screenshot = all_code or any(
        matches_any(p, XORG_SCREENSHOT_PREFIXES, XORG_SCREENSHOT_EXACT)
        or (p.startswith("runtimes/plugins/") and ("DesktopScreenshot" in p or "desktop_screenshot" in p))
        for p in non_doc_paths
    )
    frontend_code = all_code or any(
        p.startswith(("frontend/", "tests/e2e/"))
        or p in {
            ".github/workflows/test.yml",
            ".github/actions/setup-playwright-browser/action.yml",
            "packaging/scripts/ci_classify_changes.py",
        }
        for p in non_doc_paths
    )
    pure_frontend_or_e2e = (
        not all_code
        and not desktop_cross_os
        and bool(non_doc_paths)
        and all(p.startswith(("frontend/", "tests/e2e/")) for p in non_doc_paths)
    )
    backend_code = not pure_frontend_or_e2e
    fuzz = all_code or any(p.startswith(FUZZ_TRIGGER_PREFIXES) for p in non_doc_paths)

    if not backend_code:
        go_matrix = []
    elif desktop_cross_os:
        go_matrix = GO_MATRIX_ALL
    else:
        go_matrix = GO_MATRIX_LINUX

    return {
        "docs_only": "false",
        "code": "true",
        "backend_code": fmt_bool(backend_code),
        "frontend_code": fmt_bool(frontend_code),
        "desktop_cross_os": fmt_bool(desktop_cross_os),
        "javagen": fmt_bool(javagen),
        "xorg_screenshot": fmt_bool(xorg_screenshot),
        "fuzz": fmt_bool(fuzz),
        "go_matrix": fmt_json(go_matrix),
        "e2e_projects": fmt_json(["chromium", "webkit"] if webkit_needed else ["chromium"]),
        "e2e_headless_matrix": fmt_json(
            E2E_HEADLESS_MATRIX_ALL if webkit_needed else E2E_HEADLESS_MATRIX_CHROMIUM
        ),
    }


def _interop_output(
    *,
    core: bool,
    db_matrix: bool,
    nginx_matrix: bool,
    java_matrix: bool,
    node_matrix: bool,
    dotnet_matrix: bool,
    php_matrix: bool,
    lab_e2e_projects: list[str] | None = None,
) -> dict[str, str]:
    projects = lab_e2e_projects if lab_e2e_projects is not None else (["chromium"] if core else [])
    return {
        "run_interop": fmt_bool(core),
        "need_javagen_stage": fmt_bool(core or java_matrix),
        "run_lab_integration": fmt_bool(core),
        "run_lab_e2e": fmt_bool(core),
        "lab_e2e_projects": fmt_json(projects),
        "run_db_matrix": fmt_bool(db_matrix),
        "run_nginx_matrix": fmt_bool(nginx_matrix),
        "run_java_matrix": fmt_bool(java_matrix),
        "run_node_matrix": fmt_bool(node_matrix),
        "run_dotnet_matrix": fmt_bool(dotnet_matrix),
        "run_php_matrix": fmt_bool(php_matrix),
    }


def _filter_interop_paths(paths: list[str]) -> list[str]:
    return [
        p
        for p in paths
        if not is_doc_only_path(p)
        and not p.startswith("frontend/")
        and not is_headless_only_e2e_path(p)
    ]


def _matches_plugin_runtime(path: str, runtime: str) -> bool:
    parts = path.split("/")
    return len(parts) >= 5 and parts[0] == "runtimes" and parts[1] == "plugins" and bool(parts[2]) and parts[3] == runtime


def _matches_language_matrix(
    paths: list[str],
    prefixes: tuple[str, ...],
    *,
    plugin_runtime: str | None = None,
    exact: set[str] | None = None,
) -> bool:
    extra_exact = exact or set()
    return any(
        p in SHARED_MATRIX_HELPERS
        or p in extra_exact
        or p.startswith(prefixes)
        or (plugin_runtime is not None and _matches_plugin_runtime(p, plugin_runtime))
        for p in paths
    )


def _matches_db_matrix(paths: list[str], all_code: bool) -> bool:
    return all_code or any(
        matches_any(p, DB_MATRIX_PREFIXES, INTEROP_WORKFLOW_EXACT)
        or (p.startswith("runtimes/plugins/") and ("Db" in p or "db_" in p))
        for p in paths
    )


def _matches_nginx_matrix(paths: list[str], all_code: bool) -> bool:
    return all_code or any(
        matches_any(p, NGINX_MATRIX_PREFIXES, INTEROP_WORKFLOW_EXACT)
        for p in paths
    )


def _matches_interop_core(paths: list[str], all_code: bool) -> bool:
    return all_code or any(
        matches_any(p, INTEROP_CORE_PREFIXES, INTEROP_CORE_EXACT)
        or (p.startswith("tests/integration/") and not is_standalone_matrix_test_path(p))
        for p in paths
    )


def classify_interop_lab(
    event_name: str,
    paths: list[str],
    options: InteropLabOptions | None = None,
) -> dict[str, str]:
    opts = options or InteropLabOptions()
    full_mode = event_name == "schedule" or (
        event_name == "workflow_dispatch" and opts.run_all_matrices
    )
    if full_mode:
        return _interop_output(
            core=True,
            db_matrix=True,
            nginx_matrix=True,
            java_matrix=True,
            node_matrix=True,
            dotnet_matrix=True,
            php_matrix=True,
            lab_e2e_projects=["chromium", "webkit"],
        )

    if event_name == "workflow_dispatch":
        return _interop_output(
            core=opts.run_core_lab,
            db_matrix=opts.run_db_matrix,
            nginx_matrix=opts.run_nginx_matrix,
            java_matrix=opts.run_java_matrix,
            node_matrix=opts.run_node_matrix,
            dotnet_matrix=opts.run_dotnet_matrix,
            php_matrix=opts.run_php_matrix,
        )

    all_code = opts.all_code or not paths
    relevant = _filter_interop_paths(paths)
    if not all_code and not relevant:
        return _interop_output(
            core=False,
            db_matrix=False,
            nginx_matrix=False,
            java_matrix=False,
            node_matrix=False,
            dotnet_matrix=False,
            php_matrix=False,
        )

    return _interop_output(
        core=_matches_interop_core(relevant, all_code),
        db_matrix=_matches_db_matrix(relevant, all_code),
        nginx_matrix=_matches_nginx_matrix(relevant, all_code),
        java_matrix=_matches_language_matrix(
            relevant, JAVA_MATRIX_PREFIXES, plugin_runtime="java"
        ),
        node_matrix=_matches_language_matrix(
            relevant, NODE_MATRIX_PREFIXES, plugin_runtime="node"
        ),
        dotnet_matrix=_matches_language_matrix(
            relevant,
            DOTNET_MATRIX_PREFIXES,
            plugin_runtime="dotnet",
            exact=DOTNET_MATRIX_EXACT,
        ),
        php_matrix=_matches_language_matrix(
            relevant, PHP_MATRIX_PREFIXES, plugin_runtime="php"
        ),
    )


def evaluate_cli(argv: list[str], raw_paths: list[str] | None = None) -> tuple[argparse.Namespace, list[str], dict[str, str]]:
    parser = argparse.ArgumentParser(description="Classify changed paths for NoOne CI workflows")
    parser.add_argument("--workflow", required=True, choices=["test", "interop-lab"])
    parser.add_argument("--event-name", required=True)
    parser.add_argument("--all-code", action="store_true")
    parser.add_argument("--full-regression", default="false")
    parser.add_argument("--run-all-matrices", default="false")
    parser.add_argument("--run-core-lab", default="true")
    parser.add_argument("--run-db-matrix", default="false")
    parser.add_argument("--run-nginx-matrix", default="false")
    parser.add_argument("--run-java-matrix", default="false")
    parser.add_argument("--run-node-matrix", default="false")
    parser.add_argument("--run-dotnet-matrix", default="false")
    parser.add_argument("--run-php-matrix", default="false")
    parser.add_argument("--github-output", default="")
    args = parser.parse_args(argv)

    if raw_paths is None:
        raw_paths = []
        if args.event_name in {"push", "pull_request"} and not args.all_code:
            raw_paths = sys.stdin.read().splitlines()
    paths = normalize_paths(raw_paths)

    if args.workflow == "test":
        outputs = classify_test(
            args.event_name,
            paths,
            all_code=args.all_code,
            full_regression=parse_bool(args.full_regression),
        )
    else:
        outputs = classify_interop_lab(
            args.event_name,
            paths,
            InteropLabOptions(
                all_code=args.all_code,
                run_all_matrices=parse_bool(args.run_all_matrices),
                run_core_lab=parse_bool(args.run_core_lab),
                run_db_matrix=parse_bool(args.run_db_matrix),
                run_nginx_matrix=parse_bool(args.run_nginx_matrix),
                run_java_matrix=parse_bool(args.run_java_matrix),
                run_node_matrix=parse_bool(args.run_node_matrix),
                run_dotnet_matrix=parse_bool(args.run_dotnet_matrix),
                run_php_matrix=parse_bool(args.run_php_matrix),
            ),
        )
    return args, paths, outputs


def main(argv: list[str] | None = None) -> int:
    args, paths, outputs = evaluate_cli(sys.argv[1:] if argv is None else argv)

    lines = [f"{k}={v}" for k, v in outputs.items()]
    print(f"CI classification ({args.workflow}, event={args.event_name}, paths={len(paths)}, all_code={args.all_code}):")
    for line in lines:
        print(f"  {line}")

    if args.github_output:
        out_path = Path(args.github_output)
        with out_path.open("a", encoding="utf-8") as handle:
            for line in lines:
                handle.write(f"{line}\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
