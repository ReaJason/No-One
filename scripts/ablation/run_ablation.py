#!/usr/bin/env python3
import concurrent.futures
import hashlib
import io
import json
import os
import re
import secrets
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time
from pathlib import Path

SCRIPT_DIR = Path(__file__).resolve().parent
REPO_ROOT = SCRIPT_DIR.parent.parent
PROTOCOL_PATH = SCRIPT_DIR / "protocol.json"
DEFAULT_RUNS_ROOT = Path(
    "/Users/reajason/.gemini/antigravity/brain/a09ce922-fd2f-44f3-a648-000e20fc0c11/scratch/ablation_runs"
)
BRAIN_DIR = Path.home() / ".gemini" / "antigravity-cli" / "brain"
LEAK_PATTERNS = [
    "/Users/reajason/ReaJason/noone",
    ".worktrees/agent-docs-audit",
]


def load_protocol() -> dict:
    return json.loads(PROTOCOL_PATH.read_text(encoding="utf-8"))


def build_condition_archives(base_commit: str, out_dir: Path) -> dict[str, Path]:
    out_dir.mkdir(parents=True, exist_ok=True)
    archives: dict[str, Path] = {}
    base_tar = out_dir / "archive-A.tar"
    subprocess.run(
        ["git", "-C", str(REPO_ROOT), "archive", "--format=tar", "-o", str(base_tar), base_commit],
        check=True,
    )
    archives["A"] = base_tar

    for cond in ("B", "C"):
        dst_tar = out_dir / f"archive-{cond}.tar"
        overlay_root = SCRIPT_DIR / "conditions" / cond
        overlay_files: dict[str, bytes] = {}
        for p in sorted(overlay_root.rglob("*")):
            if p.is_file():
                rel = p.relative_to(overlay_root).as_posix()
                overlay_files[rel] = p.read_bytes()

        with tarfile.open(base_tar, "r") as src, tarfile.open(dst_tar, "w") as dst:
            for member in src.getmembers():
                name = member.name.lstrip("./")
                if name in overlay_files:
                    continue
                if cond in ("B", "C") and name == "docs/code-standards.md":
                    continue
                if cond == "C" and (name == "docs/subsystems" or name.startswith("docs/subsystems/")):
                    continue
                if member.isfile():
                    extracted = src.extractfile(member)
                    assert extracted is not None
                    dst.addfile(member, extracted)
                else:
                    dst.addfile(member)
            for rel, data in sorted(overlay_files.items()):
                info = tarfile.TarInfo(name=rel)
                info.size = len(data)
                info.mode = 0o644
                info.mtime = 1767225600
                dst.addfile(info, io.BytesIO(data))
        archives[cond] = dst_tar
    return archives


def init_clean_repo(archive_path: Path, target_dir: Path, install_e2e: bool) -> None:
    target_dir.mkdir(parents=True, exist_ok=True)
    with tarfile.open(archive_path, "r") as tf:
        tf.extractall(target_dir, filter="data")
    subprocess.run(
        ["pnpm", "--dir", str(target_dir / "frontend"), "install", "--frozen-lockfile", "--offline"],
        check=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
    )
    if install_e2e:
        subprocess.run(
            ["pnpm", "--dir", str(target_dir / "e2e"), "install", "--frozen-lockfile", "--offline"],
            check=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
        )
    env = os.environ.copy()
    env["GIT_AUTHOR_DATE"] = "2026-01-01T00:00:00Z"
    env["GIT_COMMITTER_DATE"] = "2026-01-01T00:00:00Z"
    subprocess.run(["git", "-C", str(target_dir), "init", "-q"], check=True, env=env)
    subprocess.run(["git", "-C", str(target_dir), "add", "-A"], check=True, env=env)
    subprocess.run(
        [
            "git",
            "-C",
            str(target_dir),
            "-c",
            "user.name=eval",
            "-c",
            "user.email=eval@local",
            "commit",
            "-q",
            "-m",
            "baseline",
        ],
        check=True,
        env=env,
    )


def verify_baselines(archives: dict[str, Path]) -> dict[str, dict]:
    tmp_root = Path(tempfile.mkdtemp(prefix="noone-verify-"))
    summary: dict[str, dict] = {}
    try:
        dirs: dict[str, Path] = {}
        for cond, tar_path in sorted(archives.items()):
            d = tmp_root / cond
            init_clean_repo(tar_path, d, install_e2e=False)
            dirs[cond] = d

        for other in ("B", "C"):
            diff_proc = subprocess.run(
                ["diff", "-rq", "--exclude=.git", "--exclude=node_modules", str(dirs["A"]), str(dirs[other])],
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
            )
            non_md_diffs = []
            for line in diff_proc.stdout.splitlines():
                if not line.strip():
                    continue
                if re.search(r"/(?:AGENTS\.md|README\.md|docs/code-standards\.md)(?:\s|$)|/docs/subsystems\b|docs:\s+(?:code-standards\.md|subsystems)$", line):
                    continue
                non_md_diffs.append(line)
            if non_md_diffs:
                raise RuntimeError(f"Non-markdown diff between A and {other}: {non_md_diffs}")

        for cond, d in sorted(dirs.items()):
            md_bytes = {}
            for p in [d / "AGENTS.md", d / "README.md", *sorted((d / "docs").rglob("*.md"))]:
                if p.is_file():
                    md_bytes[p.relative_to(d).as_posix()] = p.stat().st_size
            proc = subprocess.run(
                ["just", "check"],
                cwd=str(d),
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                text=True,
                timeout=300,
            )
            if proc.returncode != 0:
                raise RuntimeError(f"Baseline condition {cond} failed `just check`:\n{proc.stdout[-3000:]}")
            summary[cond] = {"just_check_exit": proc.returncode, "md_files": md_bytes}
            print(f"[verify] Condition {cond} passed just check ({len(md_bytes)} md files)")
        return summary
    finally:
        shutil.rmtree(tmp_root, ignore_errors=True)


def root_commit_sha(work_dir: Path) -> str:
    proc = subprocess.run(
        ["git", "-C", str(work_dir), "rev-list", "--max-parents=0", "HEAD"],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=True,
    )
    return proc.stdout.strip().splitlines()[0]


def parse_stream_and_transcript(stream_path: Path, run_dir: Path, in_scope_docs: set[str], out_scope_docs: set[str]) -> dict:
    conv_id = ""
    status = "UNKNOWN"
    duration_seconds = 0.0
    num_turns = 0
    usage = {}
    tool_calls = 0
    tool_steps_seen: set[int] = set()
    files_opened: set[str] = set()
    external_leaks: list[str] = []
    run_prefix = str(run_dir.resolve())

    def inspect_tool_call(tname: str, args_obj: object, step_idx: int | None = None) -> None:
        nonlocal tool_calls
        if step_idx is not None:
            if step_idx in tool_steps_seen:
                return
            tool_steps_seen.add(step_idx)
        tool_calls += 1
        args_str = json.dumps(args_obj, ensure_ascii=False) if args_obj is not None else ""
        for pat in LEAK_PATTERNS:
            if pat in args_str:
                external_leaks.append(f"{tname}: {pat}")
        if isinstance(args_obj, dict):
            for k in ("Path", "AbsolutePath", "SearchPath", "path"):
                val = args_obj.get(k)
                if isinstance(val, str):
                    resolved_val = str(Path(val).resolve()) if val.startswith("/") else ""
                    if resolved_val.startswith(run_prefix + "/"):
                        rel = Path(resolved_val).relative_to(run_dir.resolve()).as_posix()
                        files_opened.add(rel)
            cmd = args_obj.get("CommandLine")
            if isinstance(cmd, str):
                for doc in in_scope_docs | out_scope_docs:
                    if doc in cmd:
                        files_opened.add(doc)

    raw_lines = stream_path.read_text(encoding="utf-8", errors="replace").splitlines()
    for line in raw_lines:
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            evt = json.loads(line)
        except json.JSONDecodeError:
            continue
        etype = evt.get("event")
        if etype == "init":
            conv_id = evt.get("conversation_id", conv_id)
        elif etype == "step_update":
            su = evt.get("step_update") or {}
            if su.get("step_type") == "tool" and su.get("state") == "DONE":
                tinfo = su.get("tool_info") or {}
                tname = su.get("tool_name") or tinfo.get("name") or ""
                inspect_tool_call(tname, tinfo.get("parameters"), su.get("step_index"))
        elif etype == "result":
            res = evt.get("result") or {}
            conv_id = res.get("conversation_id", conv_id)
            status = res.get("status", status)
            duration_seconds = float(res.get("duration_seconds") or 0.0)
            num_turns = int(res.get("num_turns") or 0)
            usage = res.get("usage") or {}

    if tool_calls == 0 and conv_id:
        transcript_path = BRAIN_DIR / conv_id / ".system_generated" / "logs" / "transcript.jsonl"
        if transcript_path.is_file():
            for raw in transcript_path.read_text(encoding="utf-8", errors="replace").splitlines():
                if not raw.strip():
                    continue
                try:
                    step = json.loads(raw)
                except json.JSONDecodeError:
                    continue
                if step.get("type") == "GENERIC" or step.get("tool"):
                    tname = step.get("tool") or ""
                    if tname:
                        inspect_tool_call(tname, step.get("args"), step.get("index"))

    opened_in_scope = sorted(f for f in files_opened if f in in_scope_docs)
    opened_out_scope = sorted(f for f in files_opened if f in out_scope_docs)
    opened_other = sorted(f for f in files_opened if f not in in_scope_docs and f not in out_scope_docs)
    return {
        "conversation_id": conv_id,
        "status": status,
        "duration_seconds": round(duration_seconds, 2),
        "num_turns": num_turns,
        "tool_calls": tool_calls,
        "usage": usage,
        "external_leaks": external_leaks,
        "opened_in_scope": opened_in_scope,
        "opened_out_scope": opened_out_scope,
        "opened_other": opened_other,
    }


def run_single(run_spec: dict, protocol: dict, archive_path: Path, runs_root: Path) -> dict:
    run_id = run_spec["run_id"]
    task_id = run_spec["task"]
    cond = run_spec["condition"]
    rep = run_spec["replicate"]
    work_dir = Path(f"/tmp/noone-eval-{secrets.token_hex(6)}")
    record_dir = runs_root / run_id
    record_dir.mkdir(parents=True, exist_ok=True)
    stream_path = record_dir / "stream.jsonl"
    stderr_path = record_dir / "stderr.log"
    diff_code_path = record_dir / "code.diff"
    diff_full_path = record_dir / "full.diff"

    init_clean_repo(archive_path, work_dir, install_e2e=(task_id == "task1"))
    prompt = protocol["tasks"][task_id]["prompt"]
    timeout_s = int(protocol["worker_timeout_seconds"])
    worker_model = protocol["worker_model"]
    cmd = [
        "agy",
        "--no-server",
        "--model",
        worker_model,
        "--dangerously-skip-permissions",
        "--mode",
        "auto",
        "--disable-slash-commands",
        "--output-format",
        "stream-json",
        "--print-timeout",
        f"{timeout_s}s",
        f"-p={prompt}",
    ]

    t0 = time.monotonic()
    timed_out = False
    exit_code = -1
    with stream_path.open("w", encoding="utf-8") as out_f, stderr_path.open("w", encoding="utf-8") as err_f:
        try:
            proc = subprocess.run(
                cmd,
                cwd=str(work_dir),
                stdout=out_f,
                stderr=err_f,
                timeout=timeout_s + 30,
            )
            exit_code = proc.returncode
        except subprocess.TimeoutExpired:
            timed_out = True
            exit_code = 124
    wall_s = round(time.monotonic() - t0, 2)

    subprocess.run(["git", "-C", str(work_dir), "add", "-N", "."], check=False)
    base_sha = root_commit_sha(work_dir)
    code_diff = subprocess.run(
        ["git", "-C", str(work_dir), "diff", base_sha, "--", ".", ":!AGENTS.md", ":!README.md", ":!docs"],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    ).stdout
    full_diff = subprocess.run(
        ["git", "-C", str(work_dir), "diff", base_sha],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    ).stdout
    diff_code_path.write_text(code_diff, encoding="utf-8")
    diff_full_path.write_text(full_diff, encoding="utf-8")

    in_scope_docs = set(protocol["in_scope_baseline_bytes"].keys())
    out_scope_docs = set(protocol["out_of_scope_docs"])
    audit = parse_stream_and_transcript(stream_path, work_dir, in_scope_docs, out_scope_docs)
    if audit["status"] == "ERROR" and wall_s >= timeout_s - 5:
        timed_out = True

    meta = {
        "run_id": run_id,
        "task": task_id,
        "condition": cond,
        "replicate": rep,
        "wave": run_spec["wave"],
        "work_dir": str(work_dir),
        "exit_code": exit_code,
        "timed_out": timed_out,
        "wall_seconds": wall_s,
        "code_diff_bytes": len(code_diff.encode("utf-8")),
        "code_diff_sha256": hashlib.sha256(code_diff.encode("utf-8")).hexdigest()[:12],
        **audit,
    }
    (record_dir / "meta.json").write_text(json.dumps(meta, indent=2, ensure_ascii=False), encoding="utf-8")
    print(
        f"[run] {run_id} exit={exit_code} timeout={timed_out} wall={wall_s}s "
        f"turns={audit['num_turns']} tools={audit['tool_calls']} diff={meta['code_diff_bytes']}B "
        f"leaks={len(audit['external_leaks'])}"
    )
    return meta


def refresh_runs(runs_root: Path) -> int:
    protocol = load_protocol()
    in_scope_docs = set(protocol["in_scope_baseline_bytes"].keys())
    out_scope_docs = set(protocol["out_of_scope_docs"])
    runs_meta_path = runs_root / "runs_meta.json"
    all_meta = json.loads(runs_meta_path.read_text(encoding="utf-8"))
    refreshed = []
    for meta in all_meta:
        run_id = meta["run_id"]
        work_dir = Path(meta["work_dir"])
        record_dir = runs_root / run_id
        subprocess.run(["git", "-C", str(work_dir), "add", "-N", "."], check=False)
        base_sha = root_commit_sha(work_dir)
        code_diff = subprocess.run(
            ["git", "-C", str(work_dir), "diff", base_sha, "--", ".", ":!AGENTS.md", ":!README.md", ":!docs"],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        ).stdout
        full_diff = subprocess.run(
            ["git", "-C", str(work_dir), "diff", base_sha],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        ).stdout
        (record_dir / "code.diff").write_text(code_diff, encoding="utf-8")
        (record_dir / "full.diff").write_text(full_diff, encoding="utf-8")
        audit = parse_stream_and_transcript(record_dir / "stream.jsonl", work_dir, in_scope_docs, out_scope_docs)
        updated = {
            **meta,
            "code_diff_bytes": len(code_diff.encode("utf-8")),
            "code_diff_sha256": hashlib.sha256(code_diff.encode("utf-8")).hexdigest()[:12],
            **audit,
        }
        (record_dir / "meta.json").write_text(json.dumps(updated, indent=2, ensure_ascii=False), encoding="utf-8")
        refreshed.append(updated)
        print(
            f"[refresh] {run_id} tools={audit['tool_calls']} diff={updated['code_diff_bytes']}B "
            f"in_scope={audit['opened_in_scope']} leaks={len(audit['external_leaks'])}"
        )
    runs_meta_path.write_text(json.dumps(refreshed, indent=2, ensure_ascii=False), encoding="utf-8")
    return 0


def main() -> int:
    if len(sys.argv) > 1 and sys.argv[1] == "--refresh":
        runs_root = Path(sys.argv[2]) if len(sys.argv) > 2 else DEFAULT_RUNS_ROOT
        return refresh_runs(runs_root)
    runs_root = Path(sys.argv[1]) if len(sys.argv) > 1 else DEFAULT_RUNS_ROOT
    runs_root.mkdir(parents=True, exist_ok=True)
    protocol = load_protocol()
    archives = build_condition_archives(protocol["base_commit"], runs_root / "archives")
    verify_summary = verify_baselines(archives)
    (runs_root / "baseline_verification.json").write_text(
        json.dumps(verify_summary, indent=2, ensure_ascii=False), encoding="utf-8"
    )

    all_meta: list[dict] = []
    for wave_idx, wave in enumerate(protocol["waves"], start=1):
        print(f"[wave {wave_idx}/{len(protocol['waves'])}] launching {wave}")
        specs = [
            {
                "run_id": f"{task}_{cond}_r{rep}",
                "task": task,
                "condition": cond,
                "replicate": rep,
                "wave": wave_idx,
            }
            for task, cond, rep in wave
        ]
        with concurrent.futures.ThreadPoolExecutor(max_workers=protocol["concurrency"]) as pool:
            futs = [pool.submit(run_single, s, protocol, archives[s["condition"]], runs_root) for s in specs]
            for fut in futs:
                all_meta.append(fut.result())
        (runs_root / "runs_meta.json").write_text(
            json.dumps(all_meta, indent=2, ensure_ascii=False), encoding="utf-8"
        )

    total_leaks = sum(len(m["external_leaks"]) for m in all_meta)
    total_timeouts = sum(1 for m in all_meta if m["timed_out"])
    print(f"[done] {len(all_meta)} runs completed | timeouts={total_timeouts} | external_leaks={total_leaks}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
