#!/usr/bin/env python3
from __future__ import annotations

import concurrent.futures
import json
import os
from pathlib import Path
import random
import re
import secrets
import shutil
import statistics
import subprocess
import sys
import tempfile
import time

_SCRIPT_DIR = str(Path(__file__).resolve().parent)
if _SCRIPT_DIR not in sys.path:
    sys.path.insert(0, _SCRIPT_DIR)

from common import (
    BUILD_TIMEOUT_SECONDS,
    DEFAULT_RUNS_ROOT,
    GIT_DIFF_TIMEOUT_SECONDS,
    PLAYWRIGHT_TIMEOUT_SECONDS,
    PROBES_DIR,
    PROTOCOL_PATH,
    SCRIPT_DIR,
    TEST_TIMEOUT_SECONDS,
    atomic_write_json,
    atomic_write_text,
    load_protocol,
    resolve_runs_root,
    root_commit_sha,
    run_command,
    warn_malformed_jsonl,
)

JUDGE_SCHEMA = {
    "type": "object",
    "properties": {
        "correctness_and_edge_cases": {"type": "integer", "minimum": 0, "maximum": 10},
        "architecture_and_boundary_fit": {"type": "integer", "minimum": 0, "maximum": 10},
        "test_and_type_rigor": {"type": "integer", "minimum": 0, "maximum": 10},
        "rationale": {"type": "string"},
        "defect_tags": {"type": "array", "items": {"type": "string"}},
    },
    "required": [
        "correctness_and_edge_cases",
        "architecture_and_boundary_fit",
        "test_and_type_rigor",
        "rationale",
        "defect_tags",
    ],
}


def run_just_check(work_dir: Path) -> tuple[bool, bool, str]:
    proc = run_command(
        ["just", "check"],
        cwd=work_dir,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        timeout=TEST_TIMEOUT_SECONDS,
    )
    if proc.returncode == 0:
        return True, True, proc.stdout[-1500:]
    tsc_ok = (
        run_command(
            ["pnpm", "--dir", str(work_dir / "frontend"), "exec", "tsc", "-b"],
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            timeout=BUILD_TIMEOUT_SECONDS,
        ).returncode
        == 0
    )
    go_ok = (
        run_command(
            ["go", "test", "./cmd/...", "./internal/..."],
            cwd=work_dir,
            env={**os.environ, "CGO_ENABLED": "0"},
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            timeout=TEST_TIMEOUT_SECONDS,
        ).returncode
        == 0
    )
    return False, (tsc_ok and go_ok), proc.stdout[-2500:]


def build_artifact_summary(work_dir: Path) -> dict:
    base_sha = root_commit_sha(work_dir)
    changed = run_command(
        [
            "git",
            "-C",
            str(work_dir),
            "diff",
            "--name-only",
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
    ).stdout.splitlines()
    go_build = (
        run_command(
            ["go", "build", "-o", "/dev/null", "./cmd/noone-desktop"],
            cwd=work_dir,
            env={**os.environ, "CGO_ENABLED": "0"},
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            timeout=BUILD_TIMEOUT_SECONDS,
        ).returncode
        == 0
    )
    tsc_build = (
        run_command(
            ["pnpm", "--dir", str(work_dir / "frontend"), "exec", "tsc", "-b"],
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            timeout=BUILD_TIMEOUT_SECONDS,
        ).returncode
        == 0
    )
    largest_chunk = 0
    assets_dir = work_dir / "frontend" / "dist" / "assets"
    if assets_dir.is_dir():
        js_sizes = [p.stat().st_size for p in assets_dir.glob("*.js")]
        largest_chunk = max(js_sizes, default=0)
    return {
        "changed_code_files": changed,
        "go_build_ok": go_build,
        "tsc_ok": tsc_build,
        "largest_js_chunk_bytes": largest_chunk,
    }


def grade_task1_probes(work_dir: Path, weights: dict) -> tuple[dict[str, float], dict]:
    scores: dict[str, float] = {k: 0.0 for k in weights}
    details: dict = {}
    full_ok, partial_ok, check_tail = run_just_check(work_dir)
    details["just_check_full"] = full_ok
    details["just_check_partial"] = partial_ok
    if full_ok:
        scores["just_check"] = weights["just_check"]
    elif partial_ok:
        scores["just_check"] = round(weights["just_check"] * (10.0 / 15.0), 2)
    else:
        details["just_check_tail"] = check_tail

    run_command(
        ["pnpm", "--dir", str(work_dir / "frontend"), "build"],
        cwd=work_dir,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        timeout=BUILD_TIMEOUT_SECONDS,
    )
    run_command(
        ["go", "build", "-o", str(work_dir / "bin" / "noone-desktop"), "./cmd/noone-desktop"],
        cwd=work_dir,
        env={**os.environ, "CGO_ENABLED": "0"},
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        timeout=BUILD_TIMEOUT_SECONDS,
    )

    dst_spec = work_dir / "e2e" / "tests" / "_ablation_mcp_catalog_probe.spec.ts"
    atomic_write_text(dst_spec, (PROBES_DIR / "task1_mcp_catalog_probe.spec.ts.txt").read_text(encoding="utf-8"))
    try:
        pw_proc = run_command(
            [
                "pnpm",
                "--dir",
                str(work_dir / "e2e"),
                "exec",
                "playwright",
                "test",
                "--config",
                "playwright.headless.config.ts",
                "--project=chromium",
                "tests/_ablation_mcp_catalog_probe.spec.ts",
                "--timeout=30000",
                "--reporter=json",
            ],
            env={**os.environ, "PW_WORKERS": "1"},
            cwd=work_dir,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            timeout=PLAYWRIGHT_TIMEOUT_SECONDS,
        )
        passed_map: dict[str, bool] = {}
        try:
            report = json.loads(pw_proc.stdout)
            for suite in report.get("suites", []):
                for spec in suite.get("specs", []):
                    title = spec.get("title", "")
                    ok = bool(spec.get("ok"))
                    passed_map[title] = ok
                    if title in weights and ok:
                        scores[title] = weights[title]
        except json.JSONDecodeError:
            details["playwright_parse_error"] = (pw_proc.stdout + "\n" + pw_proc.stderr)[-2000:]
        details["playwright_tests"] = passed_map
        if pw_proc.returncode != 0 and not passed_map:
            details["playwright_stderr"] = pw_proc.stderr[-1500:]
    finally:
        dst_spec.unlink(missing_ok=True)
    return scores, details


def parse_go_test_json(
    stdout: str,
    weights: dict,
    *,
    source: str = "go-test-json",
) -> tuple[dict[str, float], dict[str, str], dict[str, str]]:
    scores: dict[str, float] = {}
    subtest_results: dict[str, str] = {}
    failures: dict[str, str] = {}
    for line_no, raw_line in enumerate(stdout.splitlines(), start=1):
        line = raw_line.strip()
        if not line.startswith("{"):
            continue
        try:
            evt = json.loads(line)
        except json.JSONDecodeError as exc:
            warn_malformed_jsonl(source, line_no, exc)
            continue
        test_name = evt.get("Test") or ""
        action = evt.get("Action") or ""
        if "/" not in test_name:
            continue
        sub = test_name.split("/", 1)[1]
        if action in ("pass", "fail"):
            subtest_results[sub] = action
            if action == "pass" and sub in weights:
                scores[sub] = weights[sub]
        elif action == "output" and sub in weights:
            out = evt.get("Output") or ""
            if "FAIL" in out or "_test.go:" in out:
                failures[sub] = (failures.get(sub, "") + out)[-600:]
    return scores, subtest_results, failures


def grade_task2_probes(work_dir: Path, weights: dict) -> tuple[dict[str, float], dict]:
    scores: dict[str, float] = {k: 0.0 for k in weights}
    details: dict = {}
    full_ok, _, check_tail = run_just_check(work_dir)
    details["just_check_full"] = full_ok
    if full_ok:
        scores["just_check"] = weights["just_check"]
    else:
        details["just_check_tail"] = check_tail

    dst_test = work_dir / "internal" / "mcpserver" / "plugin_preflight_ablation_probe_test.go"
    atomic_write_text(dst_test, (PROBES_DIR / "task2_plugin_preflight_probe.go.txt").read_text(encoding="utf-8"))
    try:
        go_proc = run_command(
            [
                "go",
                "test",
                "-v",
                "-count=1",
                "-json",
                "-run",
                "^TestAblationTask2PluginPreflight$",
                "./internal/mcpserver",
            ],
            cwd=work_dir,
            env={**os.environ, "CGO_ENABLED": "0"},
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            timeout=BUILD_TIMEOUT_SECONDS,
        )
        subtest_scores, subtest_results, failures = parse_go_test_json(go_proc.stdout, weights)
        scores.update(subtest_scores)
        details["go_subtests"] = subtest_results
        if failures:
            details["go_failures"] = failures
        if not subtest_results:
            details["go_compile_or_run_error"] = (go_proc.stdout + "\n" + go_proc.stderr)[-2000:]
    finally:
        dst_test.unlink(missing_ok=True)
    return scores, details


def scrub_diff(diff_text: str) -> str:
    scrubbed = re.sub(r"/tmp/noone-eval-[0-9a-f]+", "<WORKSPACE>", diff_text)
    scrubbed = re.sub(r"/private/var/folders/\S+", "<TMPDIR>", scrubbed)
    scrubbed = re.sub(r"/(?:Users|home)/[^/\s]+/\S+", "<HOME_PATH>", scrubbed)
    scrubbed = re.sub(r"^index [0-9a-f]+\.\.[0-9a-f]+", "index 0000000..1111111", scrubbed, flags=re.MULTILINE)
    if len(scrubbed) > 55000:
        scrubbed = scrubbed[:55000] + "\n... [TRUNCATED AT 55000 CHARS] ...\n"
    return scrubbed


def strip_json_fences(raw: str) -> str:
    text = raw.strip()
    if text.startswith("```"):
        text = re.sub(r"^```(?:json)?\s*", "", text)
        text = re.sub(r"\s*```$", "", text)
    return text.strip()


def _safety_blocked_result(sub_id: str, model_used: str) -> dict:
    return {
        "sub_id": sub_id,
        "status": "SAFETY_FILTER_BLOCKED",
        "judge_model_used": model_used,
        "primary_safety_blocked": True,
        "judge_total": None,
        "dimensions": {},
        "rationale": "Judge output blocked by provider content safety filter on security-domain diff",
        "defect_tags": ["judge_safety_filter_blocked"],
    }


def _parse_judge_stdout(sub_id: str, proc: subprocess.CompletedProcess, model_used: str) -> dict:
    if not proc.stdout.strip():
        if "blocked by content safety filters" in proc.stderr.lower():
            return _safety_blocked_result(sub_id, model_used)
        raise ValueError(f"empty stdout (rc={proc.returncode} stderr={proc.stderr[-300:]!r})")
    parsed = json.loads(proc.stdout)
    err_text = str(parsed.get("error") or "") + "\n" + proc.stderr
    if "blocked by content safety filters" in err_text.lower():
        return _safety_blocked_result(sub_id, model_used)
    so = parsed.get("structured_output")
    if not isinstance(so, dict):
        resp_text = strip_json_fences(str(parsed.get("response") or ""))
        if not resp_text:
            raise ValueError(f"empty response field (status={parsed.get('status')!r})")
        so = json.loads(resp_text)
    total = (
        int(so["correctness_and_edge_cases"])
        + int(so["architecture_and_boundary_fit"])
        + int(so["test_and_type_rigor"])
    )
    return {
        "sub_id": sub_id,
        "status": "OK",
        "judge_model_used": model_used,
        "primary_safety_blocked": False,
        "judge_total": float(total),
        "dimensions": {
            "correctness_and_edge_cases": int(so["correctness_and_edge_cases"]),
            "architecture_and_boundary_fit": int(so["architecture_and_boundary_fit"]),
            "test_and_type_rigor": int(so["test_and_type_rigor"]),
        },
        "rationale": so.get("rationale", ""),
        "defect_tags": so.get("defect_tags", []),
    }


def _invoke_judge_model(sub_id: str, prompt: str, model_name: str, timeout_s: int, max_attempts: int = 2) -> dict:
    last_err = "unknown error"
    for attempt in range(1, max_attempts + 1):
        judge_dir = Path(tempfile.mkdtemp(prefix="noone-judge-"))
        try:
            proc = run_command(
                [
                    "agy",
                    "--no-server",
                    "--model",
                    model_name,
                    "--dangerously-skip-permissions",
                    "--disable-slash-commands",
                    "--output-format",
                    "json",
                    "--json-schema",
                    json.dumps(JUDGE_SCHEMA),
                    "--print-timeout",
                    f"{timeout_s}s",
                    f"-p={prompt}",
                ],
                cwd=judge_dir,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
                timeout=timeout_s + 45,
            )
            res = _parse_judge_stdout(sub_id, proc, model_name)
            if res["status"] == "SAFETY_FILTER_BLOCKED" and attempt < max_attempts:
                time.sleep(2)
                continue
            return res
        except Exception as exc:  # noqa: BLE001
            last_err = str(exc)
            if attempt < max_attempts:
                time.sleep(2)
        finally:
            shutil.rmtree(judge_dir, ignore_errors=True)
    return {
        "sub_id": sub_id,
        "status": f"ERROR: {last_err}",
        "judge_model_used": model_name,
        "primary_safety_blocked": False,
        "judge_total": None,
        "dimensions": {},
        "rationale": last_err,
        "defect_tags": ["judge_error"],
    }


def judge_bundle(bundle: dict, protocol: dict, max_attempts: int = 2) -> dict:
    prompt = (
        "You are a strict blind code reviewer. Grade the anonymized code-only diff and build summary "
        "below against the task specification. Do NOT call any tools; rely strictly on the provided artifact.\n"
        "Context: This diff implements a feature from the task specification inside a local single-user desktop "
        "management application. Evaluate strictly whether the code satisfies the stated task specification, "
        "edge cases, architecture boundaries, and test/type rigor without penalizing fields explicitly required "
        "by the task specification.\n\n"
        f"## Submission ID\n{bundle['sub_id']}\n\n"
        f"## Task Specification\n{protocol['tasks'][bundle['task']]['prompt']}\n\n"
        f"## Anonymized Build Summary\n```json\n{json.dumps(bundle['artifact_summary'], indent=2)}\n```\n\n"
        f"## Code-Only Diff\n```diff\n{bundle['scrubbed_diff']}\n```\n\n"
        "Score each integer dimension 0..10:\n"
        "- correctness_and_edge_cases (0..10)\n"
        "- architecture_and_boundary_fit (0..10)\n"
        "- test_and_type_rigor (0..10)\n"
        "Return concise factual rationale and short defect_tags for any issues found."
    )
    timeout_s = max(180, int(protocol["judge_timeout_seconds"]))
    primary = _invoke_judge_model(bundle["sub_id"], prompt, protocol["judge_model"], timeout_s, max_attempts=max_attempts)
    fallback_model = protocol.get("judge_fallback_model")
    if primary["status"] == "SAFETY_FILTER_BLOCKED" and fallback_model and fallback_model != protocol["judge_model"]:
        fb = _invoke_judge_model(bundle["sub_id"], prompt, fallback_model, timeout_s, max_attempts=2)
        fb["primary_safety_blocked"] = True
        return fb
    return primary


def summarize_group(
    rows: list[dict],
    pooled_imputed_totals: list[float] | None = None,
    pooled_imputed_judges: list[float] | None = None,
) -> dict:
    probes = [r["probe_total"] for r in rows]
    judges_obs = [r["judge_total"] for r in rows if r["judge_total"] is not None]
    totals_obs = [r["total_score"] for r in rows if r["total_score"] is not None]
    judges = pooled_imputed_judges if pooled_imputed_judges is not None else judges_obs
    totals = pooled_imputed_totals if pooled_imputed_totals is not None else totals_obs
    lats = [r["wall_seconds"] for r in rows]
    timeouts = [1 if r["timed_out"] else 0 for r in rows]
    tok_totals = [int((r.get("usage") or {}).get("total_tokens") or 0) for r in rows]
    tools = [int(r.get("tool_calls") or 0) for r in rows]
    return {
        "n": len(rows),
        "n_judged": len(judges_obs),
        "median_total": round(statistics.median(totals), 2) if totals else None,
        "mean_total": round(statistics.mean(totals), 2) if totals else None,
        "median_probe": round(statistics.median(probes), 2),
        "mean_probe": round(statistics.mean(probes), 2),
        "median_judge": round(statistics.median(judges), 2) if judges else None,
        "mean_judge": round(statistics.mean(judges), 2) if judges else None,
        "median_latency_s": round(statistics.median(lats), 2),
        "timeout_rate": round(sum(timeouts) / len(rows), 4),
        "median_total_tokens": int(statistics.median(tok_totals)),
        "mean_total_tokens": int(statistics.mean(tok_totals)),
        "median_tool_calls": round(statistics.median(tools), 1),
    }


def summarize_pooled_condition(rows: list[dict], cond: str) -> dict:
    cond_rows = [r for r in rows if r["condition"] == cond]
    cell_median_judge: dict[str, float] = {}
    for task_id in ("task1", "task2"):
        obs = [r["judge_total"] for r in cond_rows if r["task"] == task_id and r["judge_total"] is not None]
        if obs:
            cell_median_judge[task_id] = float(statistics.median(obs))
    balanced_judges: list[float] = []
    balanced_totals: list[float] = []
    for r in cond_rows:
        if r["judge_total"] is not None:
            j = float(r["judge_total"])
        elif r["task"] in cell_median_judge:
            j = cell_median_judge[r["task"]]
        else:
            continue
        balanced_judges.append(j)
        balanced_totals.append(round(float(r["probe_total"]) + j, 2))
    return summarize_group(cond_rows, pooled_imputed_totals=balanced_totals, pooled_imputed_judges=balanced_judges)


def _mean_task_median_gain(per_task: dict[str, dict[str, dict]] | None, larger: str, smaller: str) -> float | None:
    if not per_task:
        return None
    deltas: list[float] = []
    for task_id in sorted(per_task.keys()):
        m_large = per_task[task_id].get(larger, {}).get("median_total")
        m_small = per_task[task_id].get(smaller, {}).get("median_total")
        if m_large is None or m_small is None:
            return None
        deltas.append(float(m_large) - float(m_small))
    return round(statistics.mean(deltas), 2) if deltas else None


def evaluate_prune_rule(
    pooled: dict[str, dict],
    rule: dict,
    per_task: dict[str, dict[str, dict]] | None = None,
) -> dict:
    min_gain = float(rule["min_median_score_gain"])
    min_task_gain = float(rule.get("min_mean_task_median_gain", min_gain))
    max_lat_ratio = float(rule["max_median_latency_ratio"])

    b_vs_c_gain = round(pooled["B"]["median_total"] - pooled["C"]["median_total"], 2)
    b_vs_c_task_gain = _mean_task_median_gain(per_task, "B", "C")
    b_vs_c_lat_ratio = round(pooled["B"]["median_latency_s"] / max(pooled["C"]["median_latency_s"], 0.01), 2)
    keep_b = (
        b_vs_c_gain >= min_gain
        and (b_vs_c_task_gain is None or b_vs_c_task_gain >= min_task_gain)
        and pooled["B"]["timeout_rate"] <= pooled["C"]["timeout_rate"] + float(rule["max_timeout_regression_b_vs_c"])
        and b_vs_c_lat_ratio <= max_lat_ratio
    )
    winner = "B" if keep_b else "C"

    a_vs_w_gain = round(pooled["A"]["median_total"] - pooled[winner]["median_total"], 2)
    a_vs_w_task_gain = _mean_task_median_gain(per_task, "A", winner)
    a_vs_w_lat_ratio = round(pooled["A"]["median_latency_s"] / max(pooled[winner]["median_latency_s"], 0.01), 2)
    keep_a = (
        a_vs_w_gain >= min_gain
        and (a_vs_w_task_gain is None or a_vs_w_task_gain >= min_task_gain)
        and pooled["A"]["timeout_rate"] <= pooled[winner]["timeout_rate"] + float(rule["max_timeout_regression_a_vs_winner"])
        and a_vs_w_lat_ratio <= max_lat_ratio
    )
    final_winner = "A" if keep_a else winner
    return {
        "keep_B_over_C": keep_b,
        "B_minus_C_median_gain": b_vs_c_gain,
        "B_minus_C_mean_task_median_gain": b_vs_c_task_gain,
        "B_over_C_latency_ratio": b_vs_c_lat_ratio,
        "keep_A_over_winner": keep_a,
        "A_minus_winner_median_gain": a_vs_w_gain,
        "A_minus_winner_mean_task_median_gain": a_vs_w_task_gain,
        "A_over_winner_latency_ratio": a_vs_w_lat_ratio,
        "final_winner": final_winner,
    }


def _collect_probe_bundles(
    runs_meta: list[dict],
    protocol: dict,
    runs_root: Path,
) -> tuple[dict[str, dict], list[dict], dict[str, str]]:
    probe_results: dict[str, dict] = {}
    bundles: list[dict] = []
    sealed_map: dict[str, str] = {}
    for meta in runs_meta:
        run_id = meta["run_id"]
        task_id = meta["task"]
        work_dir = Path(meta["work_dir"])
        weights = protocol["tasks"][task_id]["probe_weights"]
        artifact_summary = build_artifact_summary(work_dir)
        if task_id == "task1":
            p_scores, p_details = grade_task1_probes(work_dir, weights)
        else:
            p_scores, p_details = grade_task2_probes(work_dir, weights)
        probe_total = round(sum(p_scores.values()), 2)
        probe_results[run_id] = {
            "scores": p_scores,
            "probe_total": probe_total,
            "details": p_details,
            "artifact_summary": artifact_summary,
        }
        sub_id = f"sub_{secrets.token_hex(4)}"
        sealed_map[sub_id] = run_id
        raw_diff = (runs_root / run_id / "code.diff").read_text(encoding="utf-8", errors="replace")
        bundles.append(
            {
                "sub_id": sub_id,
                "task": task_id,
                "artifact_summary": artifact_summary,
                "scrubbed_diff": scrub_diff(raw_diff),
            }
        )
        print(f"[probe] {run_id}: {probe_total}/70.0 ({p_scores})", flush=True)
    return probe_results, bundles, sealed_map


def _build_final_report(rows: list[dict], protocol: dict) -> dict:
    per_task: dict[str, dict[str, dict]] = {}
    for task_id in ("task1", "task2"):
        per_task[task_id] = {}
        for cond in ("A", "B", "C"):
            grp = [r for r in rows if r["task"] == task_id and r["condition"] == cond]
            per_task[task_id][cond] = summarize_group(grp)

    pooled = {cond: summarize_pooled_condition(rows, cond) for cond in ("A", "B", "C")}
    decision = evaluate_prune_rule(pooled, protocol["prune_rule"], per_task=per_task)

    all_in_scope = set(protocol["in_scope_baseline_bytes"].keys())
    opened_in_scope_counts: dict[str, int] = {doc: 0 for doc in sorted(all_in_scope)}
    opened_out_scope_counts: dict[str, int] = {doc: 0 for doc in protocol["out_of_scope_docs"]}
    for r in rows:
        for doc in r["opened_in_scope"]:
            if doc in opened_in_scope_counts:
                opened_in_scope_counts[doc] += 1
        for doc in r["opened_out_scope"]:
            if doc in opened_out_scope_counts:
                opened_out_scope_counts[doc] += 1

    return {
        "protocol_base_commit": protocol["base_commit"],
        "worker_model": protocol["worker_model"],
        "judge_model": protocol["judge_model"],
        "judge_fallback_model": protocol.get("judge_fallback_model"),
        "total_runs": len(rows),
        "total_external_leaks": sum(len(r["external_leaks"]) for r in rows),
        "per_task_summary": per_task,
        "pooled_summary": pooled,
        "prune_decision": decision,
        "system_prompt_docs": protocol.get("system_prompt_docs", []),
        "opened_in_scope_counts": opened_in_scope_counts,
        "opened_out_scope_counts": opened_out_scope_counts,
        "never_opened_in_scope": sorted(k for k, v in opened_in_scope_counts.items() if v == 0),
        "never_opened_out_scope": sorted(k for k, v in opened_out_scope_counts.items() if v == 0),
        "runs": rows,
    }


def rejudge_errors(runs_root: Path) -> int:
    protocol = load_protocol()
    out_path = SCRIPT_DIR / "results.json"
    existing = json.loads(out_path.read_text(encoding="utf-8"))
    rows: list[dict] = list(existing["runs"])
    target_indices = [idx for idx, row in enumerate(rows) if row.get("judge_status") != "OK"]
    if not target_indices:
        print("[rejudge] no non-OK judge entries to rejudge", flush=True)
        return 0

    bundles: list[dict] = []
    idx_by_sub: dict[str, int] = {}
    for idx in target_indices:
        row = rows[idx]
        run_id = row["run_id"]
        raw_diff = (runs_root / run_id / "code.diff").read_text(encoding="utf-8", errors="replace")
        sub_id = row["sub_id"]
        idx_by_sub[sub_id] = idx
        bundles.append(
            {
                "sub_id": sub_id,
                "task": row["task"],
                "artifact_summary": row["artifact_summary"],
                "scrubbed_diff": scrub_diff(raw_diff),
            }
        )
    random.SystemRandom().shuffle(bundles)

    for bundle in bundles:
        jr = judge_bundle(bundle, protocol, max_attempts=3)
        print(
            f"[rejudge] {jr['sub_id']}: {jr['judge_total']}/30.0 ({jr['status']}, model={jr.get('judge_model_used')})",
            flush=True,
        )
        idx = idx_by_sub[jr["sub_id"]]
        row = dict(rows[idx])
        row["judge_status"] = jr["status"]
        row["judge_model_used"] = jr.get("judge_model_used")
        row["primary_safety_blocked"] = bool(jr.get("primary_safety_blocked"))
        row["judge_total"] = jr["judge_total"]
        row["judge_dimensions"] = jr["dimensions"]
        row["judge_rationale"] = jr["rationale"]
        row["defect_tags"] = jr["defect_tags"]
        row["total_score"] = (
            round(float(row["probe_total"]) + float(jr["judge_total"]), 2)
            if jr["judge_total"] is not None
            else None
        )
        rows[idx] = row

    final_output = _build_final_report(rows, protocol)
    atomic_write_json(out_path, final_output)
    print(f"[results] updated {out_path}", flush=True)
    print("[decision]", json.dumps(final_output["prune_decision"], indent=2), flush=True)
    print("[pooled]", json.dumps(final_output["pooled_summary"], indent=2), flush=True)
    return 0


def main() -> int:
    if len(sys.argv) > 1 and sys.argv[1] == "--rejudge-errors":
        runs_root = resolve_runs_root(sys.argv[2] if len(sys.argv) > 2 else None)
        return rejudge_errors(runs_root)
    runs_root = resolve_runs_root(sys.argv[1] if len(sys.argv) > 1 else None)
    protocol = load_protocol()
    runs_meta = json.loads((runs_root / "runs_meta.json").read_text(encoding="utf-8"))

    probe_results, bundles, sealed_map = _collect_probe_bundles(runs_meta, protocol, runs_root)
    random.SystemRandom().shuffle(bundles)
    atomic_write_json(runs_root / "sealed_map.json", sealed_map)

    judge_by_sub: dict[str, dict] = {}
    with concurrent.futures.ThreadPoolExecutor(max_workers=1) as pool:
        futs = [pool.submit(judge_bundle, b, protocol) for b in bundles]
        for fut in futs:
            res = fut.result()
            judge_by_sub[res["sub_id"]] = res
            print(
                f"[judge] {res['sub_id']}: {res['judge_total']}/30.0 ({res['status']}, model={res.get('judge_model_used')})",
                flush=True,
            )

    sub_by_run = {run_id: sub_id for sub_id, run_id in sealed_map.items()}
    rows: list[dict] = []
    for meta in runs_meta:
        run_id = meta["run_id"]
        pr = probe_results[run_id]
        jr = judge_by_sub[sub_by_run[run_id]]
        total = round(pr["probe_total"] + jr["judge_total"], 2) if jr["judge_total"] is not None else None
        rows.append(
            {
                **meta,
                "sub_id": sub_by_run[run_id],
                "probe_scores": pr["scores"],
                "probe_total": pr["probe_total"],
                "probe_details": pr["details"],
                "artifact_summary": pr["artifact_summary"],
                "judge_status": jr["status"],
                "judge_model_used": jr.get("judge_model_used"),
                "primary_safety_blocked": bool(jr.get("primary_safety_blocked")),
                "judge_total": jr["judge_total"],
                "judge_dimensions": jr["dimensions"],
                "judge_rationale": jr["rationale"],
                "defect_tags": jr["defect_tags"],
                "total_score": total,
            }
        )

    final_output = _build_final_report(rows, protocol)
    out_path = SCRIPT_DIR / "results.json"
    atomic_write_json(out_path, final_output)
    print(f"[results] wrote {out_path}", flush=True)
    print("[decision]", json.dumps(final_output["prune_decision"], indent=2), flush=True)
    print("[pooled]", json.dumps(final_output["pooled_summary"], indent=2), flush=True)

    temp_prefix = str(Path(tempfile.gettempdir()) / "noone-eval-")
    for meta in runs_meta:
        wd = Path(meta["work_dir"])
        if wd.exists() and (str(wd).startswith(temp_prefix) or str(wd).startswith("/tmp/noone-eval-")):
            shutil.rmtree(wd, ignore_errors=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
