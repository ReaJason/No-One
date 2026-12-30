#!/usr/bin/env python3
from __future__ import annotations

import concurrent.futures
import hashlib
import io
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time

_SCRIPT_DIR = str(Path(__file__).resolve().parent)
if _SCRIPT_DIR not in sys.path:
    sys.path.insert(0, _SCRIPT_DIR)

from common import (
    DEFAULT_RUNS_ROOT,
    GIT_DIFF_TIMEOUT_SECONDS,
    GIT_SHORT_TIMEOUT_SECONDS,
    PNPM_INSTALL_TIMEOUT_SECONDS,
    PROTOCOL_PATH,
    REPO_ROOT,
    SCRIPT_DIR,
    TEST_TIMEOUT_SECONDS,
    atomic_write_json,
    atomic_write_text,
    collect_git_diffs,
    load_protocol,
    resolve_runs_root,
    root_commit_sha,
    run_command,
    warn_malformed_jsonl,
)

BRAIN_DIR = Path.home() / ".gemini" / "antigravity-cli" / "brain"

RE_SUBAGENT_CONV_ID = re.compile(r'\\?"conversationId\\?"\s*:\s*\\?"([0-9a-fA-F-]{8,})\\?"')


def default_leak_patterns() -> list[str]:
    configured = os.environ.get("NOONE_ABLATION_LEAK_PATTERNS", "").strip()
    if configured:
        return [item.strip() for item in configured.split(os.pathsep) if item.strip()]
    return [
        str(REPO_ROOT),
        ".claude/worktrees",
        ".worktrees/agent-docs-audit",
    ]


LEAK_PATTERNS = default_leak_patterns()


def build_condition_archives(
    base_commit: str,
    out_dir: Path,
    *,
    repo_root: Path = REPO_ROOT,
) -> dict[str, Path]:
    out_dir.mkdir(parents=True, exist_ok=True)
    archives: dict[str, Path] = {}
    base_tar = out_dir / "archive-A.tar"
    run_command(
        ["git", "-C", str(repo_root), "archive", "--format=tar", "-o", str(base_tar), base_commit],
        check=True,
        timeout=GIT_DIFF_TIMEOUT_SECONDS,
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
                name = member.name.removeprefix("./")
                if name in overlay_files:
                    continue
                if cond in ("B", "C"):
                    if name == ".agents" or name.startswith(".agents/"):
                        continue
                    if name == "docs/archive" or name.startswith("docs/archive/"):
                        continue
                    if name == "docs/code-standards.md":
                        continue
                    if name == "docs/subsystems" or name.startswith("docs/subsystems/"):
                        continue
                if cond == "C" and (name == "docs" or name.startswith("docs/")):
                    continue
                if member.isfile():
                    extracted = src.extractfile(member)
                    if extracted is None:
                        raise RuntimeError(f"failed to extract archive member: {member.name}")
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
    run_command(
        ["pnpm", "--dir", str(target_dir / "frontend"), "install", "--frozen-lockfile", "--offline"],
        check=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        timeout=PNPM_INSTALL_TIMEOUT_SECONDS,
    )
    if install_e2e:
        run_command(
            ["pnpm", "--dir", str(target_dir / "e2e"), "install", "--frozen-lockfile", "--offline"],
            check=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            timeout=PNPM_INSTALL_TIMEOUT_SECONDS,
        )
    env = os.environ.copy()
    env["GIT_AUTHOR_DATE"] = "2026-01-01T00:00:00Z"
    env["GIT_COMMITTER_DATE"] = "2026-01-01T00:00:00Z"
    run_command(["git", "-C", str(target_dir), "init", "-q"], check=True, env=env, timeout=GIT_SHORT_TIMEOUT_SECONDS)
    run_command(["git", "-C", str(target_dir), "add", "-A"], check=True, env=env, timeout=GIT_DIFF_TIMEOUT_SECONDS)
    run_command(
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
        timeout=GIT_DIFF_TIMEOUT_SECONDS,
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

        allowed_diff_re = re.compile(
            r"/(?:AGENTS\.md|README\.md|docs/code-standards\.md)(?:\s|$)"
            r"|/docs(?:/(?:subsystems|archive))?\b"
            r"|/\.agents\b"
            r"|(?:docs|subsystems):\s+(?:code-standards\.md|subsystems|archive|[A-Za-z0-9._-]+\.md)$"
            r"|:\s+(?:\.agents|docs)$"
        )
        for other in ("B", "C"):
            diff_proc = run_command(
                ["diff", "-rq", "--exclude=.git", "--exclude=node_modules", str(dirs["A"]), str(dirs[other])],
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
                timeout=GIT_DIFF_TIMEOUT_SECONDS,
            )
            non_md_diffs = []
            for line in diff_proc.stdout.splitlines():
                if not line.strip():
                    continue
                if allowed_diff_re.search(line):
                    continue
                non_md_diffs.append(line)
            if non_md_diffs:
                raise RuntimeError(f"Non-markdown diff between A and {other}: {non_md_diffs}")

        for cond, d in sorted(dirs.items()):
            md_bytes: dict[str, int] = {}
            candidates = [d / "AGENTS.md", d / "README.md"]
            if (d / "docs").is_dir():
                candidates.extend(sorted((d / "docs").rglob("*.md")))
            if (d / ".agents").is_dir():
                candidates.extend(sorted((d / ".agents").rglob("*.md")))
            for p in candidates:
                if p.is_file():
                    md_bytes[p.relative_to(d).as_posix()] = p.stat().st_size
            if cond in ("B", "C"):
                if (d / ".agents").exists() or any(k.startswith(".agents/") for k in md_bytes):
                    raise RuntimeError(f"Condition {cond} must not contain .agents/ skills: {sorted(md_bytes)}")
                if (d / "docs" / "archive").exists() or any(k.startswith("docs/archive/") for k in md_bytes):
                    raise RuntimeError(f"Condition {cond} must not contain docs/archive/: {sorted(md_bytes)}")
            if cond == "C":
                if (d / "docs").exists() or set(md_bytes.keys()) != {"AGENTS.md", "README.md"}:
                    raise RuntimeError(f"Condition C must contain only AGENTS.md and README.md, got: {sorted(md_bytes)}")
            proc = run_command(
                ["just", "check"],
                cwd=d,
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                text=True,
                timeout=TEST_TIMEOUT_SECONDS,
            )
            if proc.returncode != 0:
                raise RuntimeError(f"Baseline condition {cond} failed `just check`:\n{proc.stdout[-3000:]}")
            summary[cond] = {"just_check_exit": proc.returncode, "md_files": md_bytes}
            print(f"[verify] Condition {cond} passed just check ({len(md_bytes)} md/skill files, {sum(md_bytes.values())} B)")
        return summary
    finally:
        shutil.rmtree(tmp_root, ignore_errors=True)


def _record_path_if_in_run(val: str, run_dir: Path, run_prefix: str, files_opened: set[str]) -> None:
    if not isinstance(val, str) or not val.startswith("/"):
        return
    try:
        resolved_val = str(Path(val).resolve())
    except OSError:
        return
    if resolved_val.startswith(run_prefix + "/"):
        rel = Path(resolved_val).relative_to(run_dir.resolve()).as_posix()
        files_opened.add(rel)


def _normalize_args(obj: object) -> object:
    if isinstance(obj, str):
        if len(obj) >= 2 and obj[0] == '"' and obj[-1] == '"':
            try:
                decoded = json.loads(obj)
                if isinstance(decoded, str):
                    return decoded
            except json.JSONDecodeError:
                pass
        return obj
    if isinstance(obj, list):
        return [_normalize_args(item) for item in obj]
    if isinstance(obj, dict):
        return {k: _normalize_args(v) for k, v in obj.items()}
    return obj


def _extract_subagent_ids(raw_obj: object) -> list[str]:
    if raw_obj is None:
        return []
    if isinstance(raw_obj, str):
        return RE_SUBAGENT_CONV_ID.findall(raw_obj)
    return RE_SUBAGENT_CONV_ID.findall(json.dumps(raw_obj, ensure_ascii=False))


def _record_tool_call(
    tname: str,
    args_obj: object,
    step_key: tuple[str, str] | None,
    *,
    run_dir: Path,
    run_prefix: str,
    all_tracked_docs: set[str],
    tool_steps_seen: set[tuple[str, str]],
    files_opened: set[str],
    external_leaks: list[str],
    leak_patterns: list[str],
) -> bool:
    if step_key is not None:
        if step_key in tool_steps_seen:
            return False
        tool_steps_seen.add(step_key)
    norm_args = _normalize_args(args_obj)
    args_str = json.dumps(norm_args, ensure_ascii=False) if norm_args is not None else ""
    for pat in leak_patterns:
        if pat and pat in args_str:
            entry = f"{tname}: {pat}"
            if entry not in external_leaks:
                external_leaks.append(entry)
    if isinstance(norm_args, dict):
        for key in ("Path", "AbsolutePath", "SearchPath", "DirectoryPath", "path"):
            val = norm_args.get(key)
            if isinstance(val, str):
                _record_path_if_in_run(val, run_dir, run_prefix, files_opened)
        paths_val = norm_args.get("paths")
        if isinstance(paths_val, list):
            for item in paths_val:
                if isinstance(item, str):
                    _record_path_if_in_run(item, run_dir, run_prefix, files_opened)
        cmd = norm_args.get("CommandLine")
        if isinstance(cmd, str):
            for doc in all_tracked_docs:
                if doc in cmd:
                    files_opened.add(doc)
    return True


def _parse_transcript_file(
    transcript_path: Path,
    conv_scope: str,
    *,
    count_tools: bool,
    run_dir: Path,
    run_prefix: str,
    all_tracked_docs: set[str],
    tool_steps_seen: set[tuple[str, str]],
    files_opened: set[str],
    external_leaks: list[str],
    leak_patterns: list[str],
    brain_dir: Path,
    visited_convs: set[str],
) -> int:
    if not transcript_path.is_file():
        return 0
    tool_calls = 0
    child_convs: set[str] = set()
    for line_no, raw in enumerate(
        transcript_path.read_text(encoding="utf-8", errors="replace").splitlines(),
        start=1,
    ):
        if not raw.strip():
            continue
        try:
            step = json.loads(raw)
        except json.JSONDecodeError as exc:
            warn_malformed_jsonl(transcript_path, line_no, exc)
            continue
        step_type = step.get("type") or ""
        step_idx = step.get("step_index")
        if step_idx is None:
            step_idx = step.get("index")
        if step_idx is None:
            step_idx = line_no

        tc_list = step.get("tool_calls")
        if isinstance(tc_list, list):
            for call_i, call in enumerate(tc_list):
                if not isinstance(call, dict):
                    continue
                tname = call.get("name") or ""
                if tname and _record_tool_call(
                    tname,
                    call.get("args"),
                    (conv_scope, f"tc:{step_idx}:{call_i}"),
                    run_dir=run_dir,
                    run_prefix=run_prefix,
                    all_tracked_docs=all_tracked_docs,
                    tool_steps_seen=tool_steps_seen,
                    files_opened=files_opened,
                    external_leaks=external_leaks,
                    leak_patterns=leak_patterns,
                ):
                    if count_tools:
                        tool_calls += 1

        if step.get("tool"):
            tname = step.get("tool") or ""
            if tname and _record_tool_call(
                tname,
                step.get("args"),
                (conv_scope, f"legacy:{step_idx}"),
                run_dir=run_dir,
                run_prefix=run_prefix,
                all_tracked_docs=all_tracked_docs,
                tool_steps_seen=tool_steps_seen,
                files_opened=files_opened,
                external_leaks=external_leaks,
                leak_patterns=leak_patterns,
            ):
                if count_tools:
                    tool_calls += 1
            if tname == "invoke_subagent":
                for cid in _extract_subagent_ids(step.get("output")):
                    if cid not in visited_convs:
                        child_convs.add(cid)

        if step_type == "GENERIC":
            content = step.get("content")
            if isinstance(content, str) and "conversationId" in content:
                for cid in _extract_subagent_ids(content):
                    if cid not in visited_convs:
                        child_convs.add(cid)

    for cid in sorted(child_convs):
        visited_convs.add(cid)
        child_path = brain_dir / cid / ".system_generated" / "logs" / "transcript.jsonl"
        tool_calls += _parse_transcript_file(
            child_path,
            cid,
            count_tools=True,
            run_dir=run_dir,
            run_prefix=run_prefix,
            all_tracked_docs=all_tracked_docs,
            tool_steps_seen=tool_steps_seen,
            files_opened=files_opened,
            external_leaks=external_leaks,
            leak_patterns=leak_patterns,
            brain_dir=brain_dir,
            visited_convs=visited_convs,
        )
    return tool_calls


def _parse_stream_events(
    stream_path: Path,
    *,
    run_dir: Path,
    run_prefix: str,
    all_tracked_docs: set[str],
    tool_steps_seen: set[tuple[str, str]],
    files_opened: set[str],
    external_leaks: list[str],
    leak_patterns: list[str],
) -> tuple[str, str, float, int, dict, int]:
    conv_id = ""
    status = "UNKNOWN"
    duration_seconds = 0.0
    num_turns = 0
    usage: dict = {}
    tool_calls = 0

    raw_lines = stream_path.read_text(encoding="utf-8", errors="replace").splitlines()
    for line_no, raw_line in enumerate(raw_lines, start=1):
        line = raw_line.strip()
        if not line.startswith("{"):
            continue
        try:
            evt = json.loads(line)
        except json.JSONDecodeError as exc:
            warn_malformed_jsonl(stream_path, line_no, exc)
            continue
        etype = evt.get("event")
        if etype == "init":
            conv_id = evt.get("conversation_id", conv_id)
        elif etype == "step_update":
            su = evt.get("step_update") or {}
            if su.get("step_type") == "tool" and su.get("state") == "DONE":
                tinfo = su.get("tool_info") or {}
                tname = su.get("tool_name") or tinfo.get("name") or ""
                idx = su.get("step_index")
                step_key = ("main", f"stream:{idx}") if idx is not None else None
                if _record_tool_call(
                    tname,
                    tinfo.get("parameters"),
                    step_key,
                    run_dir=run_dir,
                    run_prefix=run_prefix,
                    all_tracked_docs=all_tracked_docs,
                    tool_steps_seen=tool_steps_seen,
                    files_opened=files_opened,
                    external_leaks=external_leaks,
                    leak_patterns=leak_patterns,
                ):
                    tool_calls += 1
        elif etype == "result":
            res = evt.get("result") or {}
            conv_id = res.get("conversation_id", conv_id)
            status = res.get("status", status)
            duration_seconds = float(res.get("duration_seconds") or 0.0)
            num_turns = int(res.get("num_turns") or 0)
            usage = res.get("usage") or {}
    return conv_id, status, duration_seconds, num_turns, usage, tool_calls


def parse_stream_and_transcript(
    stream_path: Path,
    run_dir: Path,
    in_scope_docs: set[str],
    out_scope_docs: set[str],
    *,
    brain_dir: Path | None = None,
    leak_patterns: list[str] | None = None,
) -> dict:
    tool_steps_seen: set[tuple[str, str]] = set()
    files_opened: set[str] = set()
    external_leaks: list[str] = []
    run_prefix = str(run_dir.resolve())
    all_tracked_docs = in_scope_docs | out_scope_docs
    active_leak_patterns = LEAK_PATTERNS if leak_patterns is None else leak_patterns

    conv_id, status, duration_seconds, num_turns, usage, stream_tool_calls = _parse_stream_events(
        stream_path,
        run_dir=run_dir,
        run_prefix=run_prefix,
        all_tracked_docs=all_tracked_docs,
        tool_steps_seen=tool_steps_seen,
        files_opened=files_opened,
        external_leaks=external_leaks,
        leak_patterns=active_leak_patterns,
    )
    tool_calls = stream_tool_calls

    if conv_id:
        active_brain_dir = BRAIN_DIR if brain_dir is None else brain_dir
        transcript_path = active_brain_dir / conv_id / ".system_generated" / "logs" / "transcript.jsonl"
        visited: set[str] = {conv_id}
        tool_calls += _parse_transcript_file(
            transcript_path,
            "main",
            count_tools=(stream_tool_calls == 0),
            run_dir=run_dir,
            run_prefix=run_prefix,
            all_tracked_docs=all_tracked_docs,
            tool_steps_seen=tool_steps_seen,
            files_opened=files_opened,
            external_leaks=external_leaks,
            leak_patterns=active_leak_patterns,
            brain_dir=active_brain_dir,
            visited_convs=visited,
        )

    return {
        "conversation_id": conv_id,
        "status": status,
        "duration_seconds": round(duration_seconds, 2),
        "num_turns": num_turns,
        "tool_calls": tool_calls,
        "usage": usage,
        "external_leaks": external_leaks,
        "opened_in_scope": sorted(f for f in files_opened if f in in_scope_docs),
        "opened_out_scope": sorted(f for f in files_opened if f in out_scope_docs),
        "opened_other": sorted(f for f in files_opened if f not in in_scope_docs and f not in out_scope_docs),
    }


def run_single(run_spec: dict, protocol: dict, archive_path: Path, runs_root: Path) -> dict:
    run_id = run_spec["run_id"]
    task_id = run_spec["task"]
    cond = run_spec["condition"]
    rep = run_spec["replicate"]
    work_dir = Path(tempfile.gettempdir()) / f"noone-eval-{secrets.token_hex(6)}"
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
            proc = run_command(
                cmd,
                cwd=work_dir,
                stdout=out_f,
                stderr=err_f,
                timeout=timeout_s + 30,
            )
            exit_code = proc.returncode
        except subprocess.TimeoutExpired:
            timed_out = True
            exit_code = 124
    wall_s = round(time.monotonic() - t0, 2)

    code_diff, full_diff = collect_git_diffs(work_dir)
    atomic_write_text(diff_code_path, code_diff)
    atomic_write_text(diff_full_path, full_diff)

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
    atomic_write_json(record_dir / "meta.json", meta)
    print(
        f"[run] {run_id} exit={exit_code} timeout={timed_out} wall={wall_s}s "
        f"turns={audit['num_turns']} tools={audit['tool_calls']} diff={meta['code_diff_bytes']}B "
        f"opened={audit['opened_in_scope']} leaks={len(audit['external_leaks'])}",
        flush=True,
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
        code_diff, full_diff = collect_git_diffs(work_dir)
        atomic_write_text(record_dir / "code.diff", code_diff)
        atomic_write_text(record_dir / "full.diff", full_diff)
        audit = parse_stream_and_transcript(record_dir / "stream.jsonl", work_dir, in_scope_docs, out_scope_docs)
        updated = {
            **meta,
            "code_diff_bytes": len(code_diff.encode("utf-8")),
            "code_diff_sha256": hashlib.sha256(code_diff.encode("utf-8")).hexdigest()[:12],
            **audit,
        }
        atomic_write_json(record_dir / "meta.json", updated)
        refreshed.append(updated)
        print(
            f"[refresh] {run_id} tools={audit['tool_calls']} diff={updated['code_diff_bytes']}B "
            f"in_scope={audit['opened_in_scope']} leaks={len(audit['external_leaks'])}"
        )
    atomic_write_json(runs_meta_path, refreshed)
    return 0


def main() -> int:
    if len(sys.argv) > 1 and sys.argv[1] == "--refresh":
        runs_root = resolve_runs_root(sys.argv[2] if len(sys.argv) > 2 else None)
        return refresh_runs(runs_root)
    runs_root = resolve_runs_root(sys.argv[1] if len(sys.argv) > 1 else None)
    runs_root.mkdir(parents=True, exist_ok=True)
    protocol = load_protocol()
    archives = build_condition_archives(protocol["base_commit"], runs_root / "archives")
    verify_summary = verify_baselines(archives)
    atomic_write_json(runs_root / "baseline_verification.json", verify_summary)

    all_meta: list[dict] = []
    for wave_idx, wave in enumerate(protocol["waves"], start=1):
        print(f"[wave {wave_idx}/{len(protocol['waves'])}] launching {wave}", flush=True)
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
        atomic_write_json(runs_root / "runs_meta.json", all_meta)

    total_leaks = sum(len(m["external_leaks"]) for m in all_meta)
    total_timeouts = sum(1 for m in all_meta if m["timed_out"])
    print(f"[done] {len(all_meta)} runs completed | timeouts={total_timeouts} | external_leaks={total_leaks}", flush=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
