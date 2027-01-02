#!/usr/bin/env python3
"""Tier-0 incremental per-turn verification runner for NoOne."""

from __future__ import annotations

import argparse
from concurrent.futures import ThreadPoolExecutor, as_completed
from dataclasses import dataclass, field
import os
from pathlib import Path
import posixpath
import re
import shutil
import subprocess
import sys
import time

GO_SOURCE_PREFIXES = ("cmd/", "internal/", "tests/")
ASSET_GUARDRAIL_PREFIXES = ("internal/assets/", "runtimes/connectors/", "runtimes/plugins/")
INTEGRATION_MATRIX_RUN_REGEX = (
    "^(Test(Java|Spring|Node|PHP|DotNet)MatrixTargetGroupingAndIsolation"
    "|TestContainerMatrixGateAndTimeoutBudget)$"
)
OXFMT_EXTS = (
    ".ts",
    ".tsx",
    ".js",
    ".jsx",
    ".mjs",
    ".cjs",
    ".json",
    ".css",
    ".html",
    ".md",
    ".yml",
    ".yaml",
)
OXLINT_EXTS = (".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs")
FRONTEND_I18N_CATALOG_FILES = {
    "src/lib/i18n.tsx",
    "src/lib/i18n/en.ts",
    "src/lib/i18n/zh.ts",
    "scripts/check-i18n.mjs",
}
SHEBANG_SH_RE = re.compile(
    r"^#!\s*(?:/.*)?(?:/bin/|/env\s+(?:-S\s+)?)(?:ba)?sh(?:\s|$)"
)


@dataclass(frozen=True)
class CheckTask:
    name: str
    cmd: list[str]
    cwd: Path
    env: dict[str, str] = field(default_factory=dict)
    fail_on_stdout: bool = False
    fail_on_stderr: bool = False


@dataclass(frozen=True)
class TaskResult:
    task: CheckTask
    ok: bool
    returncode: int
    duration_ms: float
    stdout: str
    stderr: str


def normalize_rel_path(raw: str, repo_root: Path) -> str:
    cleaned = raw.strip()
    if not cleaned:
        return ""
    candidate = Path(cleaned)
    if candidate.is_absolute():
        try:
            cleaned = candidate.resolve().relative_to(repo_root.resolve()).as_posix()
        except ValueError:
            cleaned = candidate.as_posix()
    else:
        cleaned = cleaned.replace("\\", "/")
    while cleaned.startswith("./"):
        cleaned = cleaned[2:]
    return cleaned.strip("/") if cleaned != "." else ""


def parse_porcelain_z(payload: bytes) -> list[str]:
    parts = payload.split(b"\x00")
    paths: list[str] = []
    idx = 0
    while idx < len(parts):
        entry = parts[idx]
        if not entry:
            idx += 1
            continue
        if len(entry) >= 4 and entry[2:3] == b" ":
            status = entry[:2].decode("latin1")
            path1 = entry[3:].decode("utf-8", errors="surrogateescape")
            if path1:
                paths.append(path1)
            if status[0] in ("R", "C") and idx + 1 < len(parts):
                idx += 1
                orig = parts[idx].decode("utf-8", errors="surrogateescape")
                if orig:
                    paths.append(orig)
        idx += 1
    return paths


def collect_changed_paths(repo_root: Path, explicit_files: list[str] | None = None) -> list[str]:
    if explicit_files:
        normalized = [normalize_rel_path(f, repo_root) for f in explicit_files]
        return sorted({p for p in normalized if p})

    found: set[str] = set()
    status_proc = subprocess.run(
        ["git", "status", "--porcelain", "-uall", "-z"],
        cwd=repo_root,
        capture_output=True,
        check=True,
    )
    for raw in parse_porcelain_z(status_proc.stdout):
        norm = normalize_rel_path(raw, repo_root)
        if norm:
            found.add(norm)

    diff_proc = subprocess.run(
        ["git", "diff", "--name-only", "HEAD", "-z"],
        cwd=repo_root,
        capture_output=True,
        check=False,
    )
    if diff_proc.returncode == 0:
        for chunk in diff_proc.stdout.split(b"\x00"):
            if chunk:
                norm = normalize_rel_path(chunk.decode("utf-8", errors="surrogateescape"), repo_root)
                if norm:
                    found.add(norm)

    return sorted(found)


def resolve_golangci_lint_bin() -> str:
    found = shutil.which("golangci-lint")
    if found:
        return found
    go_bin = shutil.which("go")
    if go_bin:
        proc = subprocess.run(
            [go_bin, "env", "GOPATH"],
            capture_output=True,
            text=True,
            check=False,
        )
        gopath = proc.stdout.strip()
        if proc.returncode == 0 and gopath:
            candidate = Path(gopath) / "bin" / ("golangci-lint.exe" if os.name == "nt" else "golangci-lint")
            if candidate.is_file():
                return str(candidate)
    return "golangci-lint"


def detect_i18n_files_flag(repo_root: Path) -> bool:
    script = repo_root / "frontend" / "scripts" / "check-i18n.mjs"
    if not script.is_file():
        return False
    try:
        return "--files" in script.read_text(encoding="utf-8")
    except OSError:
        return False


def _is_shell_hook_file(repo_root: Path, rel_path: str, existing_files: set[str] | None) -> bool:
    if existing_files is not None:
        return rel_path in existing_files
    full = repo_root / rel_path
    if not full.is_file():
        return False
    try:
        with full.open("r", encoding="utf-8", errors="replace") as handle:
            first_line = handle.readline().rstrip("\r\n")
        return bool(SHEBANG_SH_RE.match(first_line))
    except OSError:
        return False


def plan_tasks(
    repo_root: Path,
    changed_paths: list[str],
    *,
    existing_files: set[str] | None = None,
    existing_go_dirs: set[str] | None = None,
    i18n_supports_files: bool | None = None,
    golangci_lint_bin: str | None = None,
    python_bin: str | None = None,
) -> list[CheckTask]:
    normalized = sorted({normalize_rel_path(p, repo_root) for p in changed_paths if normalize_rel_path(p, repo_root)})
    if not normalized:
        return []

    def file_exists(rel: str) -> bool:
        if existing_files is not None:
            return rel in existing_files
        return (repo_root / rel).is_file()

    def dir_has_go(rel_dir: str) -> bool:
        if not rel_dir:
            return False
        if existing_go_dirs is not None:
            return rel_dir in existing_go_dirs
        if existing_files is not None:
            return any(f.endswith(".go") and posixpath.dirname(f) == rel_dir for f in existing_files)
        target = repo_root / rel_dir
        return target.is_dir() and any(target.glob("*.go"))

    py_exe = python_bin or sys.executable
    lint_bin: str | None = golangci_lint_bin

    def get_lint_bin() -> str:
        nonlocal lint_bin
        if lint_bin is None:
            lint_bin = resolve_golangci_lint_bin()
        return lint_bin

    tasks: list[CheckTask] = []

    # 1. Go domain
    changed_existing_go = [
        p for p in normalized if p.startswith(GO_SOURCE_PREFIXES) and p.endswith(".go") and file_exists(p)
    ]
    go_pkg_dirs: set[str] = set()
    for p in normalized:
        if p.startswith(GO_SOURCE_PREFIXES):
            parent = posixpath.dirname(p)
            if dir_has_go(parent):
                go_pkg_dirs.add(f"./{parent}")
        if p.startswith(ASSET_GUARDRAIL_PREFIXES) or p in ("go.mod", "go.sum"):
            if dir_has_go("internal/guardrails"):
                go_pkg_dirs.add("./internal/guardrails")

    sorted_go_pkgs = sorted(go_pkg_dirs)
    interop_pkgs = [
        d for d in sorted_go_pkgs if d == "./tests/interop" or d.startswith("./tests/interop/")
    ]
    integration_pkgs = [
        d for d in sorted_go_pkgs if d == "./tests/integration" or d.startswith("./tests/integration/")
    ]
    unit_pkgs = [
        d for d in sorted_go_pkgs if d not in interop_pkgs and d not in integration_pkgs
    ]

    if changed_existing_go:
        tasks.append(
            CheckTask(
                name="go-fmt",
                cmd=[get_lint_bin(), "fmt", "--diff", *changed_existing_go],
                cwd=repo_root,
                env={"CGO_ENABLED": "0"},
                fail_on_stdout=True,
                fail_on_stderr=True,
            )
        )
    if unit_pkgs:
        tasks.append(
            CheckTask(
                name="go-test",
                cmd=["go", "test", "-short", *unit_pkgs],
                cwd=repo_root,
                env={"CGO_ENABLED": "0"},
            )
        )
    if interop_pkgs:
        tasks.append(
            CheckTask(
                name="go-test-interop",
                cmd=["go", "test", "-short", "-tags=interop", *interop_pkgs],
                cwd=repo_root,
                env={"CGO_ENABLED": "0"},
            )
        )
    if integration_pkgs:
        tasks.append(
            CheckTask(
                name="go-test-integration-matrix",
                cmd=[
                    "go",
                    "test",
                    "-short",
                    "-run",
                    INTEGRATION_MATRIX_RUN_REGEX,
                    *integration_pkgs,
                ],
                cwd=repo_root,
                env={"CGO_ENABLED": "0"},
            )
        )
    non_interop_lint_pkgs = sorted(unit_pkgs + integration_pkgs)
    if non_interop_lint_pkgs:
        tasks.append(
            CheckTask(
                name="go-lint",
                cmd=[get_lint_bin(), "run", "--new-from-rev=HEAD", *non_interop_lint_pkgs],
                cwd=repo_root,
                env={"CGO_ENABLED": "0"},
            )
        )
    if interop_pkgs:
        tasks.append(
            CheckTask(
                name="go-lint-interop",
                cmd=[get_lint_bin(), "run", "--build-tags=interop", "--new-from-rev=HEAD", *interop_pkgs],
                cwd=repo_root,
                env={"CGO_ENABLED": "0"},
            )
        )

    # 2. Frontend domain
    fe_all = [p[len("frontend/") :] for p in normalized if p.startswith("frontend/") and len(p) > len("frontend/")]
    if fe_all:
        supports_i18n_files = (
            detect_i18n_files_flag(repo_root) if i18n_supports_files is None else i18n_supports_files
        )
        fe_dir = repo_root / "frontend"
        fe_existing = [r for r in fe_all if file_exists(f"frontend/{r}")]
        fe_fmt = [r for r in fe_existing if r.endswith(OXFMT_EXTS)]
        fe_lint = [r for r in fe_existing if r.endswith(OXLINT_EXTS)]
        if fe_fmt:
            tasks.append(
                CheckTask(
                    name="frontend-fmt",
                    cmd=["./node_modules/.bin/oxfmt", "--check", *fe_fmt],
                    cwd=fe_dir,
                )
            )
        if fe_lint:
            tasks.append(
                CheckTask(
                    name="frontend-lint",
                    cmd=[
                        "./node_modules/.bin/oxlint",
                        "--type-aware",
                        "--deny-warnings",
                        "--report-unused-disable-directives",
                        *fe_lint,
                    ],
                    cwd=fe_dir,
                )
            )
        tasks.append(
            CheckTask(
                name="frontend-typecheck",
                cmd=["./node_modules/.bin/tsc", "-b"],
                cwd=fe_dir,
            )
        )

        run_all_fe_tests = any(
            r == "src/api.ts"
            or r.startswith("src/lib/i18n")
            or r in ("package.json", "tsconfig.json", "tsconfig.app.json")
            for r in fe_all
        )
        if run_all_fe_tests:
            tasks.append(
                CheckTask(
                    name="frontend-test",
                    cmd=["node", "--test", "src/**/*.test.ts"],
                    cwd=fe_dir,
                )
            )
        else:
            mapped_fe_tests: set[str] = set()
            for r in fe_all:
                if r.endswith(".test.ts") and file_exists(f"frontend/{r}"):
                    mapped_fe_tests.add(r)
                elif r.startswith("src/") and r.endswith((".ts", ".tsx")):
                    stem = r[:-4] if r.endswith(".tsx") else r[:-3]
                    cand = f"{stem}.test.ts"
                    if file_exists(f"frontend/{cand}"):
                        mapped_fe_tests.add(cand)
            if mapped_fe_tests:
                tasks.append(
                    CheckTask(
                        name="frontend-test",
                        cmd=["node", "--test", *sorted(mapped_fe_tests)],
                        cwd=fe_dir,
                    )
                )

        catalog_touched = any(r in FRONTEND_I18N_CATALOG_FILES for r in fe_all)
        deleted_src_ts = any(
            r.startswith("src/") and r.endswith((".ts", ".tsx")) and not file_exists(f"frontend/{r}")
            for r in fe_all
        )
        changed_src_ts = [
            r for r in fe_existing if r.startswith("src/") and r.endswith((".ts", ".tsx"))
        ]
        if catalog_touched or deleted_src_ts:
            tasks.append(
                CheckTask(
                    name="frontend-i18n",
                    cmd=["node", "scripts/check-i18n.mjs"],
                    cwd=fe_dir,
                )
            )
        elif changed_src_ts:
            i18n_cmd = (
                ["node", "scripts/check-i18n.mjs", "--files", *changed_src_ts]
                if supports_i18n_files
                else ["node", "scripts/check-i18n.mjs"]
            )
            tasks.append(
                CheckTask(
                    name="frontend-i18n",
                    cmd=i18n_cmd,
                    cwd=fe_dir,
                )
            )

        need_vite_build = any(
            r in ("vite.config.ts", "package.json", "index.html") or r.endswith(".css")
            for r in fe_all
        )
        if need_vite_build:
            tasks.append(
                CheckTask(
                    name="frontend-build",
                    cmd=["./node_modules/.bin/vite", "build"],
                    cwd=fe_dir,
                )
            )

    # 3. E2E domain
    e2e_all = [
        p[len("tests/e2e/") :] for p in normalized if p.startswith("tests/e2e/") and len(p) > len("tests/e2e/")
    ]
    if e2e_all:
        e2e_dir = repo_root / "tests" / "e2e"
        e2e_existing = [r for r in e2e_all if file_exists(f"tests/e2e/{r}")]
        e2e_fmt = [r for r in e2e_existing if r.endswith(OXFMT_EXTS)]
        e2e_lint = [r for r in e2e_existing if r.endswith(OXLINT_EXTS)]
        if e2e_fmt:
            tasks.append(
                CheckTask(
                    name="e2e-fmt",
                    cmd=["./node_modules/.bin/oxfmt", "--check", *e2e_fmt],
                    cwd=e2e_dir,
                )
            )
        if e2e_lint:
            tasks.append(
                CheckTask(
                    name="e2e-lint",
                    cmd=[
                        "./node_modules/.bin/oxlint",
                        "--type-aware",
                        "--deny-warnings",
                        "--report-unused-disable-directives",
                        *e2e_lint,
                    ],
                    cwd=e2e_dir,
                )
            )
        tasks.append(
            CheckTask(
                name="e2e-typecheck",
                cmd=["./node_modules/.bin/tsc", "--noEmit"],
                cwd=e2e_dir,
            )
        )

    # 4. Shell domain
    sh_files: list[str] = []
    for p in normalized:
        if p.endswith(".sh") and file_exists(p):
            sh_files.append(p)
        elif p.startswith(".githooks/") and _is_shell_hook_file(repo_root, p, existing_files):
            sh_files.append(p)
    if sh_files:
        tasks.append(
            CheckTask(
                name="shell-check",
                cmd=["bash", "-n", *sh_files],
                cwd=repo_root,
            )
        )

    # 5. Python scripts / justfile domain
    py_triggers = [
        p
        for p in normalized
        if p == "justfile"
        or (
            p.startswith(("packaging/scripts/", "tests/scripts/"))
            and "__pycache__" not in p
            and not p.endswith(".pyc")
        )
    ]
    if py_triggers:
        mapped_py_tests: set[str] = set()
        need_full_discover = False
        for p in py_triggers:
            if p in ("justfile", "tests/scripts/with_lab_lock.py"):
                cand = "tests/scripts/tests/test_with_lab_lock.py"
                if file_exists(cand):
                    mapped_py_tests.add(cand)
                else:
                    need_full_discover = True
            elif p.startswith("tests/scripts/tests/test_") and p.endswith(".py"):
                if file_exists(p):
                    mapped_py_tests.add(p)
                else:
                    need_full_discover = True
            elif p.startswith("tests/scripts/windows-lab/"):
                cand = "tests/scripts/tests/test_windows_lab.py"
                if file_exists(cand):
                    mapped_py_tests.add(cand)
                else:
                    need_full_discover = True
            elif p.startswith("tests/scripts/qa/"):
                cand = "tests/scripts/tests/test_exploratory_qa.py"
                if file_exists(cand):
                    mapped_py_tests.add(cand)
                else:
                    need_full_discover = True
            elif p in ("packaging/scripts/build-javagen.sh", "packaging/scripts/ensure-dev-javagen.sh"):
                cand = "tests/scripts/tests/test_javagen_distribution.py"
                if file_exists(cand):
                    mapped_py_tests.add(cand)
            else:
                stem = Path(p).stem.replace("-", "_")
                cand = f"tests/scripts/tests/test_{stem}.py"
                if file_exists(cand):
                    mapped_py_tests.add(cand)
                elif p.endswith(".py") or p.startswith("tests/scripts/tests/"):
                    need_full_discover = True

        if need_full_discover:
            tasks.append(
                CheckTask(
                    name="script-test",
                    cmd=[py_exe, "-m", "unittest", "discover", "-s", "tests/scripts/tests", "-p", "test_*.py"],
                    cwd=repo_root,
                )
            )
        elif mapped_py_tests:
            tasks.append(
                CheckTask(
                    name="script-test",
                    cmd=[py_exe, "-m", "unittest", *sorted(mapped_py_tests)],
                    cwd=repo_root,
                )
            )

    return tasks


def _run_one_task(task: CheckTask) -> TaskResult:
    env = os.environ.copy()
    env.update(task.env)
    t0 = time.perf_counter()
    proc = subprocess.run(
        task.cmd,
        cwd=task.cwd,
        env=env,
        capture_output=True,
        text=True,
        check=False,
    )
    elapsed_ms = (time.perf_counter() - t0) * 1000.0
    ok = proc.returncode == 0
    if task.fail_on_stdout and proc.stdout.strip():
        ok = False
    if task.fail_on_stderr and proc.stderr.strip():
        ok = False
    return TaskResult(
        task=task,
        ok=ok,
        returncode=proc.returncode,
        duration_ms=elapsed_ms,
        stdout=proc.stdout,
        stderr=proc.stderr,
    )


def execute_tasks(tasks: list[CheckTask], *, max_workers: int | None = None) -> tuple[bool, list[TaskResult], float]:
    t0 = time.perf_counter()
    if not tasks:
        return True, [], (time.perf_counter() - t0) * 1000.0

    workers = max_workers or min(len(tasks), max(4, os.cpu_count() or 4))
    ordered_results: list[TaskResult | None] = [None] * len(tasks)
    with ThreadPoolExecutor(max_workers=workers) as pool:
        future_to_idx = {pool.submit(_run_one_task, task): idx for idx, task in enumerate(tasks)}
        for future in as_completed(future_to_idx):
            idx = future_to_idx[future]
            ordered_results[idx] = future.result()

    results = [res for res in ordered_results if res is not None]
    all_ok = all(r.ok for r in results)
    total_ms = (time.perf_counter() - t0) * 1000.0
    return all_ok, results, total_ms


def main(argv: list[str] | None = None) -> int:
    t0 = time.perf_counter()
    parser = argparse.ArgumentParser(description="Run incremental per-turn checks for touched NoOne files.")
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="Print planned commands without executing them.",
    )
    parser.add_argument(
        "files",
        nargs="*",
        help="Explicit changed paths (defaults to git status + git diff HEAD).",
    )
    args = parser.parse_args(argv)

    repo_root = Path(__file__).resolve().parents[2]
    changed = collect_changed_paths(repo_root, args.files)
    tasks = plan_tasks(repo_root, changed)

    if not tasks:
        total_ms = (time.perf_counter() - t0) * 1000.0
        print(f"check-turn: no affected checks ({len(changed)} changed paths, total {total_ms:.1f} ms)")
        return 0

    if args.dry_run:
        for task in tasks:
            rel_cwd = "." if task.cwd == repo_root else task.cwd.relative_to(repo_root).as_posix()
            print(f"[PLAN] {task.name} (cwd={rel_cwd}): {' '.join(task.cmd)}")
        total_ms = (time.perf_counter() - t0) * 1000.0
        print(f"check-turn: planned {len(tasks)} task(s) in {total_ms:.1f} ms")
        return 0

    _, results, _ = execute_tasks(tasks)
    total_ms = (time.perf_counter() - t0) * 1000.0
    all_ok = True
    for res in results:
        status = "PASS" if res.ok else "FAIL"
        print(f"[{status}] {res.task.name}: {res.duration_ms:.1f} ms")
        if not res.ok:
            all_ok = False
            if res.stdout.strip():
                print(res.stdout.rstrip(), file=sys.stderr)
            if res.stderr.strip():
                print(res.stderr.rstrip(), file=sys.stderr)

    verdict = "PASS" if all_ok else "FAIL"
    print(f"check-turn: {verdict} ({len(results)} task(s), total {total_ms:.1f} ms)")
    return 0 if all_ok else 1


if __name__ == "__main__":
    raise SystemExit(main())
