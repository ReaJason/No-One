#!/usr/bin/env python3
"""Classify changed repository paths into GitHub Actions routing outputs."""

from __future__ import annotations

import argparse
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

DOC_EXACT_PATHS = {".gitignore", "LICENSE", "THIRD_PARTY_NOTICES"}

SHARED_MATRIX_HELPERS = {
    "tests/integration/http_download_matrix_helpers_test.go",
    "tests/integration/plugin_matrix_assertions_test.go",
    "tests/integration/recon_matrix_helpers_test.go",
}

DESKTOP_CROSS_OS_PREFIXES = (
    "cmd/",
    "native/",
    "packaging/",
    "plugins/java_code_exec/",
    "plugins/dotnet_assembly/",
    "plugins/dotnet_snippet/",
    "plugins/dotnet_interop/",
    "plugins/dotnet_bundle/",
    "plugins/dotnet_shared/",
    "scripts/lib/",
    "scripts/tools/packaging/",
    "internal/javaexec/",
    "internal/dotnetexec/",
    "internal/update/",
    "internal/desktopscreenshot/",
    "internal/applog/",
    "internal/sqlitedb/",
)

DESKTOP_CROSS_OS_EXACT = {
    "mygo.json",
    "app_icon.png",
    "scripts/build-macos.sh",
    "scripts/build-windows.sh",
    "scripts/build-linux.sh",
    "scripts/build-native-helper.sh",
    "e2e/tests/webkit-compat.spec.ts",
    "go.mod",
    "go.sum",
    ".github/workflows/test.yml",
    "scripts/ci_classify_changes.py",
}

WEBKIT_E2E_PREFIXES = (
    "cmd/",
    "frontend/",
    "e2e/tests/helpers/",
)

WEBKIT_E2E_EXACT = {
    "e2e/tests/webkit-compat.spec.ts",
    "e2e/playwright.headless.config.ts",
    ".github/workflows/test.yml",
    "scripts/ci_classify_changes.py",
}

JAVAGEN_PREFIXES = (
    "javagen-cli/",
    "internal/javagen/",
    "internal/scriptgen/",
    "internal/builder/",
    "connectors/java/",
    "scripts/tests/",
)

JAVAGEN_EXACT = {
    "e2e/tests/javagen-ui.spec.ts",
    "scripts/javagen_distribution.py",
    "scripts/build-javagen.sh",
    "scripts/ensure-dev-javagen.sh",
    "scripts/build-jre.sh",
    ".github/workflows/test.yml",
    "scripts/ci_classify_changes.py",
}

XORG_SCREENSHOT_PREFIXES = ("internal/desktopscreenshot/",)

XORG_SCREENSHOT_EXACT = {
    "scripts/with-desktop-screenshot-xorg.sh",
    "e2e/tests/desktop-screenshot.spec.ts",
    ".github/workflows/test.yml",
    "scripts/ci_classify_changes.py",
}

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
    "tests/integration/ws_endpoint_",
    "tests/integration/testdata/spring_matrix/",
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
    "tests/integration/testdata/nextjs_rsc_cve/",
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
        "tests/integration/apusic_",
        "tests/integration/bes_",
        "tests/integration/inforsuite_",
        "tests/integration/tongweb_",
        "tests/integration/suo5_",
        "tests/integration/windows_iis_",
    )
)

INTEROP_CORE_PREFIXES = (
    "cmd/",
    "connectors/",
    "native/",
    "plugins/",
    "internal/",
    "javagen-cli/",
    "lab/",
    "tests/interop/",
    "e2e/tests/helpers/",
    "scripts/",
)

INTEROP_CORE_EXACT = {
    "e2e/tests/mvp.spec.ts",
    "e2e/tests/javagen.spec.ts",
    "e2e/playwright.config.ts",
    "go.mod",
    "go.sum",
    ".github/workflows/interop-lab.yml",
}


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
    if path == "e2e/playwright.headless.config.ts":
        return True
    if path.startswith("e2e/tests/") and path.endswith(".spec.ts"):
        return path not in {"e2e/tests/mvp.spec.ts", "e2e/tests/javagen.spec.ts"}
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
            "desktop_cross_os": "true",
            "javagen": "true",
            "xorg_screenshot": "true",
            "fuzz": "true",
            "go_matrix": fmt_json(GO_MATRIX_ALL),
            "e2e_projects": fmt_json(["chromium", "webkit"]),
        }

    if event_name == "workflow_dispatch":
        return {
            "docs_only": "false",
            "code": "true",
            "desktop_cross_os": "false",
            "javagen": "true",
            "xorg_screenshot": "false",
            "fuzz": "false",
            "go_matrix": fmt_json(GO_MATRIX_LINUX),
            "e2e_projects": fmt_json(["chromium"]),
        }

    if not all_code and not paths:
        all_code = True

    if not all_code and all(is_doc_only_path(p) for p in paths):
        return {
            "docs_only": "true",
            "code": "false",
            "desktop_cross_os": "false",
            "javagen": "false",
            "xorg_screenshot": "false",
            "fuzz": "false",
            "go_matrix": fmt_json([]),
            "e2e_projects": fmt_json([]),
        }

    desktop_cross_os = all_code or any(
        matches_any(p, DESKTOP_CROSS_OS_PREFIXES, DESKTOP_CROSS_OS_EXACT) for p in paths
    )
    webkit_needed = all_code or any(
        matches_any(p, WEBKIT_E2E_PREFIXES, WEBKIT_E2E_EXACT) for p in paths
    )
    javagen = all_code or any(
        matches_any(p, JAVAGEN_PREFIXES, JAVAGEN_EXACT) for p in paths
    )
    xorg_screenshot = all_code or any(
        matches_any(p, XORG_SCREENSHOT_PREFIXES, XORG_SCREENSHOT_EXACT)
        or (p.startswith("plugins/") and ("DesktopScreenshot" in p or "desktop_screenshot" in p))
        for p in paths
    )

    return {
        "docs_only": "false",
        "code": "true",
        "desktop_cross_os": fmt_bool(desktop_cross_os),
        "javagen": fmt_bool(javagen),
        "xorg_screenshot": fmt_bool(xorg_screenshot),
        "fuzz": "false",
        "go_matrix": fmt_json(GO_MATRIX_ALL if desktop_cross_os else GO_MATRIX_LINUX),
        "e2e_projects": fmt_json(["chromium", "webkit"] if webkit_needed else ["chromium"]),
    }


def classify_interop_lab(
    event_name: str,
    paths: list[str],
    *,
    all_code: bool = False,
    run_all_matrices: bool = False,
    run_core_lab: bool = True,
    run_db_matrix: bool = False,
    run_nginx_matrix: bool = False,
    run_java_matrix: bool = False,
    run_node_matrix: bool = False,
    run_dotnet_matrix: bool = False,
    run_php_matrix: bool = False,
) -> dict[str, str]:
    full_mode = event_name == "schedule" or (event_name == "workflow_dispatch" and run_all_matrices)
    if full_mode:
        return {
            "run_interop": "true",
            "need_javagen_stage": "true",
            "run_lab_integration": "true",
            "run_lab_e2e": "true",
            "lab_e2e_projects": fmt_json(["chromium", "webkit"]),
            "run_db_matrix": "true",
            "run_nginx_matrix": "true",
            "run_java_matrix": "true",
            "run_node_matrix": "true",
            "run_dotnet_matrix": "true",
            "run_php_matrix": "true",
        }

    if event_name == "workflow_dispatch":
        need_javagen_stage = run_core_lab or run_java_matrix
        return {
            "run_interop": fmt_bool(run_core_lab),
            "need_javagen_stage": fmt_bool(need_javagen_stage),
            "run_lab_integration": fmt_bool(run_core_lab),
            "run_lab_e2e": fmt_bool(run_core_lab),
            "lab_e2e_projects": fmt_json(["chromium"] if run_core_lab else []),
            "run_db_matrix": fmt_bool(run_db_matrix),
            "run_nginx_matrix": fmt_bool(run_nginx_matrix),
            "run_java_matrix": fmt_bool(run_java_matrix),
            "run_node_matrix": fmt_bool(run_node_matrix),
            "run_dotnet_matrix": fmt_bool(run_dotnet_matrix),
            "run_php_matrix": fmt_bool(run_php_matrix),
        }

    if not all_code and not paths:
        all_code = True

    relevant = [
        p
        for p in paths
        if not is_doc_only_path(p)
        and not p.startswith("frontend/")
        and not is_headless_only_e2e_path(p)
    ]

    if not all_code and not relevant:
        return {
            "run_interop": "false",
            "need_javagen_stage": "false",
            "run_lab_integration": "false",
            "run_lab_e2e": "false",
            "lab_e2e_projects": fmt_json([]),
            "run_db_matrix": "false",
            "run_nginx_matrix": "false",
            "run_java_matrix": "false",
            "run_node_matrix": "false",
            "run_dotnet_matrix": "false",
            "run_php_matrix": "false",
        }

    java_matrix = any(
        p in SHARED_MATRIX_HELPERS
        or p.startswith(
            (
                "connectors/java/",
                "plugins/java/",
                "plugins/java_container/",
                "plugins/java_code_exec/",
                "plugins/java_inspector/",
                "plugins/linux_priv_audit/",
                "plugins/memory_dump/",
                "plugins/priv_core/",
                "javagen-cli/",
                "internal/javagen/",
                "internal/javacontainer/",
                "internal/javainspector/",
                "internal/javaclass/",
                "internal/linuxaudit/",
            )
            + JAVA_MATRIX_TEST_PREFIXES
        )
        for p in relevant
    )
    node_matrix = any(
        p in SHARED_MATRIX_HELPERS
        or p.startswith(("connectors/nodejs/", "plugins/nodejs/") + NODE_MATRIX_TEST_PREFIXES)
        for p in relevant
    )
    dotnet_matrix = any(
        p in SHARED_MATRIX_HELPERS
        or p == "scripts/build-roslyn-pack.sh"
        or p.startswith(
            (
                "connectors/dotnet/",
                "plugins/dotnet/",
                "plugins/dotnet_assembly/",
                "plugins/dotnet_snippet/",
                "plugins/dotnet_interop/",
                "plugins/dotnet_bundle/",
                "plugins/dotnet_shared/",
                "plugins/dotnet_native_helper/",
                "internal/dotnetgen/",
                "internal/dotnetcontainer/",
                "internal/dotnetexec/",
            )
            + DOTNET_MATRIX_TEST_PREFIXES
        )
        for p in relevant
    )
    php_matrix = any(
        p in SHARED_MATRIX_HELPERS
        or p.startswith(("connectors/php/", "plugins/php/") + PHP_MATRIX_TEST_PREFIXES)
        for p in relevant
    )

    db_matrix = all_code or any(
        p.startswith(
            (
                "internal/dbmanager/",
                "connectors/",
                "tests/integration/database_manager_",
            )
        )
        or p in {".github/workflows/interop-lab.yml", "scripts/ci_classify_changes.py"}
        or (p.startswith("plugins/") and ("Db" in p or "db_" in p))
        for p in relevant
    )
    nginx_matrix = all_code or any(
        p.startswith(
            (
                "internal/comm/",
                "internal/tunnelproxy/",
                "internal/builder/",
                "internal/scriptgen/",
                "connectors/",
                "tests/integration/nginx_proxy_",
            )
        )
        or p in {".github/workflows/interop-lab.yml", "scripts/ci_classify_changes.py"}
        for p in relevant
    )

    core = all_code or any(
        matches_any(p, INTEROP_CORE_PREFIXES, INTEROP_CORE_EXACT)
        or (p.startswith("tests/integration/") and not is_standalone_matrix_test_path(p))
        for p in relevant
    )

    need_javagen_stage = core or java_matrix
    return {
        "run_interop": fmt_bool(core),
        "need_javagen_stage": fmt_bool(need_javagen_stage),
        "run_lab_integration": fmt_bool(core),
        "run_lab_e2e": fmt_bool(core),
        "lab_e2e_projects": fmt_json(["chromium"] if core else []),
        "run_db_matrix": fmt_bool(db_matrix),
        "run_nginx_matrix": fmt_bool(nginx_matrix),
        "run_java_matrix": fmt_bool(java_matrix),
        "run_node_matrix": fmt_bool(node_matrix),
        "run_dotnet_matrix": fmt_bool(dotnet_matrix),
        "run_php_matrix": fmt_bool(php_matrix),
    }


def main(argv: list[str] | None = None) -> int:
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

    raw_paths: list[str] = []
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
            all_code=args.all_code,
            run_all_matrices=parse_bool(args.run_all_matrices),
            run_core_lab=parse_bool(args.run_core_lab),
            run_db_matrix=parse_bool(args.run_db_matrix),
            run_nginx_matrix=parse_bool(args.run_nginx_matrix),
            run_java_matrix=parse_bool(args.run_java_matrix),
            run_node_matrix=parse_bool(args.run_node_matrix),
            run_dotnet_matrix=parse_bool(args.run_dotnet_matrix),
            run_php_matrix=parse_bool(args.run_php_matrix),
        )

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
