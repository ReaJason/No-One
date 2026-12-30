from __future__ import annotations

from collections.abc import Mapping
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

SCRIPT_DIR = Path(__file__).resolve().parent
REPO_ROOT = SCRIPT_DIR.parent.parent
PROTOCOL_PATH = SCRIPT_DIR / "protocol.json"
PROBES_DIR = SCRIPT_DIR / "probes"
RUNS_ROOT_ENV = "NOONE_ABLATION_RUNS_ROOT"
DEFAULT_RUNS_ROOT = Path(
    os.environ.get(RUNS_ROOT_ENV) or (Path(tempfile.gettempdir()) / "noone-ablation-runs")
)

GIT_SHORT_TIMEOUT_SECONDS = 60
GIT_DIFF_TIMEOUT_SECONDS = 120
PNPM_INSTALL_TIMEOUT_SECONDS = 300
BUILD_TIMEOUT_SECONDS = 180
TEST_TIMEOUT_SECONDS = 300
PLAYWRIGHT_TIMEOUT_SECONDS = 240


def resolve_runs_root(
    cli_arg: str | None = None,
    env: Mapping[str, str] | None = None,
) -> Path:
    if cli_arg:
        return Path(cli_arg).expanduser()
    source_env = os.environ if env is None else env
    configured = source_env.get(RUNS_ROOT_ENV, "").strip()
    if configured:
        return Path(configured).expanduser()
    return Path(tempfile.gettempdir()) / "noone-ablation-runs"


def load_protocol(path: Path | None = None) -> dict:
    target = PROTOCOL_PATH if path is None else path
    return json.loads(target.read_text(encoding="utf-8"))


def atomic_write_text(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(
        mode="w",
        encoding="utf-8",
        newline="\n",
        dir=path.parent,
        prefix=path.name + ".",
        delete=False,
    ) as handle:
        tmp = Path(handle.name)
        try:
            handle.write(text)
            handle.flush()
            os.fsync(handle.fileno())
        except BaseException:
            tmp.unlink(missing_ok=True)
            raise
    os.replace(tmp, path)


def atomic_write_json(path: Path, value: object, *, ensure_ascii: bool = False) -> None:
    atomic_write_text(path, json.dumps(value, indent=2, ensure_ascii=ensure_ascii))


def run_command(
    cmd: list[str],
    *,
    timeout: int | float,
    cwd: Path | str | None = None,
    env: Mapping[str, str] | None = None,
    stdout=None,
    stderr=None,
    text: bool = False,
    check: bool = False,
) -> subprocess.CompletedProcess:
    if timeout is None or timeout <= 0:
        raise ValueError(f"subprocess timeout must be positive, got {timeout!r}")
    return subprocess.run(
        cmd,
        cwd=str(cwd) if cwd is not None else None,
        env=dict(env) if env is not None else None,
        stdout=stdout,
        stderr=stderr,
        text=text,
        check=check,
        timeout=timeout,
    )


def root_commit_sha(work_dir: Path) -> str:
    proc = run_command(
        ["git", "-C", str(work_dir), "rev-list", "--max-parents=0", "HEAD"],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=True,
        timeout=GIT_SHORT_TIMEOUT_SECONDS,
    )
    return proc.stdout.strip().splitlines()[0]


def collect_git_diffs(work_dir: Path) -> tuple[str, str]:
    run_command(
        ["git", "-C", str(work_dir), "add", "-N", "."],
        check=False,
        timeout=GIT_SHORT_TIMEOUT_SECONDS,
    )
    base_sha = root_commit_sha(work_dir)
    code_diff = run_command(
        [
            "git",
            "-C",
            str(work_dir),
            "diff",
            base_sha,
            "--",
            ".",
            ":!AGENTS.md",
            ":!README.md",
            ":!docs",
            ":!.agents",
        ],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        timeout=GIT_DIFF_TIMEOUT_SECONDS,
    ).stdout
    full_diff = run_command(
        ["git", "-C", str(work_dir), "diff", base_sha],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        timeout=GIT_DIFF_TIMEOUT_SECONDS,
    ).stdout
    return code_diff, full_diff


def warn_malformed_jsonl(source: Path | str, line_no: int, exc: json.JSONDecodeError) -> None:
    print(
        f"[ablation] warning: skipping malformed JSONL line {line_no} in {source}: {exc}",
        file=sys.stderr,
    )
