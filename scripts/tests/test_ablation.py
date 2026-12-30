import contextlib
import io
import json
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest

REPO_ROOT = Path(__file__).resolve().parents[2]
ABLATION_DIR = REPO_ROOT / "scripts" / "ablation"
if str(ABLATION_DIR) not in sys.path:
    sys.path.insert(0, str(ABLATION_DIR))

import common
import grade_ablation
import run_ablation


class TestAblation(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="ablation-test-")
        self.base = Path(self.temp.name)

    def tearDown(self):
        self.temp.cleanup()

    def test_portable_default_runs_root_and_overrides(self):
        default_root = common.resolve_runs_root(env={})
        self.assertNotIn("/Users/reajason", str(default_root))
        self.assertNotIn("/Users/reajason", str(common.DEFAULT_RUNS_ROOT))
        self.assertEqual(default_root.name, "noone-ablation-runs")

        env_root = common.resolve_runs_root(env={common.RUNS_ROOT_ENV: str(self.base / "env-runs")})
        self.assertEqual(env_root, self.base / "env-runs")

        cli_root = common.resolve_runs_root(
            str(self.base / "cli-runs"),
            env={common.RUNS_ROOT_ENV: str(self.base / "env-runs")},
        )
        self.assertEqual(cli_root, self.base / "cli-runs")

    def test_load_protocol_reads_repo_protocol(self):
        protocol = common.load_protocol()
        self.assertIn("base_commit", protocol)
        self.assertIn("tasks", protocol)
        self.assertIn("prune_rule", protocol)

    def test_atomic_writers_leave_no_temp_files(self):
        text_path = self.base / "nested" / "sample.txt"
        common.atomic_write_text(text_path, "hello\nworld\n")
        self.assertEqual(text_path.read_text(encoding="utf-8"), "hello\nworld\n")
        self.assertEqual([p.name for p in text_path.parent.iterdir()], ["sample.txt"])

        json_path = self.base / "nested" / "meta.json"
        common.atomic_write_json(json_path, {"ok": True, "count": 3})
        self.assertEqual(json.loads(json_path.read_text(encoding="utf-8")), {"ok": True, "count": 3})
        self.assertEqual(sorted(p.name for p in json_path.parent.iterdir()), ["meta.json", "sample.txt"])

    def test_run_command_enforces_positive_timeout(self):
        with self.assertRaises(ValueError):
            common.run_command([sys.executable, "-c", "pass"], timeout=0)

        with self.assertRaises(subprocess.TimeoutExpired):
            common.run_command(
                [sys.executable, "-c", "import time; time.sleep(5)"],
                timeout=0.1,
            )

    def test_git_root_commit_sha_and_collect_git_diffs(self):
        repo = self.base / "git-repo"
        repo.mkdir()
        (repo / "AGENTS.md").write_text("baseline agents\n", encoding="utf-8")
        (repo / ".agents" / "skills" / "demo").mkdir(parents=True)
        (repo / ".agents" / "skills" / "demo" / "SKILL.md").write_text("skill\n", encoding="utf-8")
        (repo / "app.py").write_text("x = 1\n", encoding="utf-8")
        common.run_command(["git", "-C", str(repo), "init", "-q"], check=True, timeout=30)
        common.run_command(["git", "-C", str(repo), "add", "-A"], check=True, timeout=30)
        common.run_command(
            [
                "git",
                "-C",
                str(repo),
                "-c",
                "user.name=test",
                "-c",
                "user.email=test@local",
                "commit",
                "-q",
                "-m",
                "init",
            ],
            check=True,
            timeout=30,
        )

        sha = common.root_commit_sha(repo)
        self.assertEqual(len(sha), 40)

        (repo / "AGENTS.md").write_text("updated agents\n", encoding="utf-8")
        (repo / ".agents" / "skills" / "demo" / "SKILL.md").write_text("updated skill\n", encoding="utf-8")
        (repo / "app.py").write_text("x = 2\n", encoding="utf-8")
        (repo / "new_file.py").write_text("y = 3\n", encoding="utf-8")

        code_diff, full_diff = common.collect_git_diffs(repo)
        self.assertIn("app.py", code_diff)
        self.assertIn("new_file.py", code_diff)
        self.assertNotIn("AGENTS.md", code_diff)
        self.assertNotIn("SKILL.md", code_diff)
        self.assertIn("AGENTS.md", full_diff)
        self.assertIn("SKILL.md", full_diff)

    def test_parse_stream_and_transcript_logs_malformed_jsonl_warnings(self):
        run_dir = self.base / "work"
        (run_dir / "docs").mkdir(parents=True)
        in_scope_doc = run_dir / "docs" / "in-scope.md"
        out_scope_doc = run_dir / "docs" / "out-scope.md"
        in_scope_doc.write_text("in\n", encoding="utf-8")
        out_scope_doc.write_text("out\n", encoding="utf-8")

        stream_path = self.base / "stream.jsonl"
        stream_lines = [
            json.dumps({"event": "init", "conversation_id": "conv-123"}),
            "{not valid json",
            json.dumps(
                {
                    "event": "step_update",
                    "step_update": {
                        "step_type": "tool",
                        "state": "DONE",
                        "step_index": 1,
                        "tool_name": "view_file",
                        "tool_info": {"parameters": {"AbsolutePath": str(in_scope_doc)}},
                    },
                }
            ),
            json.dumps(
                {
                    "event": "step_update",
                    "step_update": {
                        "step_type": "tool",
                        "state": "DONE",
                        "step_index": 2,
                        "tool_name": "run_command",
                        "tool_info": {"parameters": {"CommandLine": "cat docs/out-scope.md && echo .worktrees/agent-docs-audit"}},
                    },
                }
            ),
            json.dumps(
                {
                    "event": "result",
                    "result": {
                        "conversation_id": "conv-123",
                        "status": "OK",
                        "duration_seconds": 12.345,
                        "num_turns": 4,
                        "usage": {"total_tokens": 900},
                    },
                }
            ),
        ]
        stream_path.write_text("\n".join(stream_lines) + "\n", encoding="utf-8")

        stderr_buf = io.StringIO()
        with contextlib.redirect_stderr(stderr_buf):
            audit = run_ablation.parse_stream_and_transcript(
                stream_path,
                run_dir,
                {"docs/in-scope.md"},
                {"docs/out-scope.md"},
                leak_patterns=[".worktrees/agent-docs-audit"],
            )

        self.assertEqual(audit["conversation_id"], "conv-123")
        self.assertEqual(audit["status"], "OK")
        self.assertEqual(audit["tool_calls"], 2)
        self.assertEqual(audit["opened_in_scope"], ["docs/in-scope.md"])
        self.assertEqual(audit["opened_out_scope"], ["docs/out-scope.md"])
        self.assertEqual(audit["external_leaks"], ["run_command: .worktrees/agent-docs-audit"])
        self.assertIn("skipping malformed JSONL line 2", stderr_buf.getvalue())

    def test_parse_transcript_fallback_logs_malformed_jsonl_warnings(self):
        run_dir = self.base / "work-fallback"
        run_dir.mkdir()
        brain_dir = self.base / "brain"
        transcript_path = brain_dir / "conv-fb" / ".system_generated" / "logs" / "transcript.jsonl"
        transcript_path.parent.mkdir(parents=True)
        transcript_path.write_text(
            "{corrupt transcript line\n"
            + json.dumps({"type": "GENERIC", "tool": "grep", "index": 1, "args": {"CommandLine": "docs/in.md"}})
            + "\n",
            encoding="utf-8",
        )
        stream_path = self.base / "stream-empty-tools.jsonl"
        stream_path.write_text(
            json.dumps({"event": "init", "conversation_id": "conv-fb"}) + "\n",
            encoding="utf-8",
        )

        stderr_buf = io.StringIO()
        with contextlib.redirect_stderr(stderr_buf):
            audit = run_ablation.parse_stream_and_transcript(
                stream_path,
                run_dir,
                {"docs/in.md"},
                set(),
                brain_dir=brain_dir,
            )

        self.assertEqual(audit["tool_calls"], 1)
        self.assertEqual(audit["opened_in_scope"], ["docs/in.md"])
        self.assertIn("skipping malformed JSONL line 1", stderr_buf.getvalue())

    def test_parse_transcript_recurses_into_subagent_logs(self):
        run_dir = self.base / "work-sub"
        (run_dir / "docs").mkdir(parents=True)
        sub_doc = run_dir / "docs" / "sub-doc.md"
        sub_doc.write_text("sub\n", encoding="utf-8")
        cli_sub_doc = run_dir / "docs" / "cli-sub-doc.md"
        cli_sub_doc.write_text("cli-sub\n", encoding="utf-8")
        brain_dir = self.base / "brain-sub"

        parent_tx = brain_dir / "conv-parent" / ".system_generated" / "logs" / "transcript.jsonl"
        parent_tx.parent.mkdir(parents=True)
        parent_tx.write_text(
            "\n".join(
                [
                    json.dumps(
                        {
                            "type": "GENERIC",
                            "tool": "invoke_subagent",
                            "index": 1,
                            "args": {"Prompt": "inspect"},
                            "output": '{"conversationId": "11111111-2222-3333-4444-555555555555"}',
                        }
                    ),
                    json.dumps(
                        {
                            "step_index": 2,
                            "type": "PLANNER_RESPONSE",
                            "tool_calls": [{"name": "invoke_subagent", "args": {"Prompt": '"inspect cli"'}}],
                        }
                    ),
                    json.dumps(
                        {
                            "step_index": 3,
                            "type": "GENERIC",
                            "content": 'Created the following subagent:\n{\n  "conversationId": "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"\n}',
                        }
                    ),
                ]
            )
            + "\n",
            encoding="utf-8",
        )

        child_tx = (
            brain_dir
            / "11111111-2222-3333-4444-555555555555"
            / ".system_generated"
            / "logs"
            / "transcript.jsonl"
        )
        child_tx.parent.mkdir(parents=True)
        child_tx.write_text(
            json.dumps(
                {
                    "type": "GENERIC",
                    "tool": "read_file",
                    "index": 1,
                    "args": {"Path": str(sub_doc)},
                }
            )
            + "\n",
            encoding="utf-8",
        )

        cli_child_tx = (
            brain_dir
            / "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
            / ".system_generated"
            / "logs"
            / "transcript.jsonl"
        )
        cli_child_tx.parent.mkdir(parents=True)
        cli_child_tx.write_text(
            json.dumps(
                {
                    "step_index": 1,
                    "type": "PLANNER_RESPONSE",
                    "tool_calls": [
                        {
                            "name": "read_file",
                            "args": {"Path": json.dumps(str(cli_sub_doc))},
                        }
                    ],
                }
            )
            + "\n",
            encoding="utf-8",
        )

        stream_path = self.base / "stream-parent.jsonl"
        stream_path.write_text(
            json.dumps({"event": "init", "conversation_id": "conv-parent"}) + "\n",
            encoding="utf-8",
        )

        audit = run_ablation.parse_stream_and_transcript(
            stream_path,
            run_dir,
            {"docs/sub-doc.md", "docs/cli-sub-doc.md"},
            set(),
            brain_dir=brain_dir,
        )
        self.assertEqual(audit["tool_calls"], 4)
        self.assertEqual(audit["opened_in_scope"], ["docs/cli-sub-doc.md", "docs/sub-doc.md"])

    def test_grade_parse_go_test_json_logs_malformed_jsonl_warnings(self):
        stdout = "\n".join(
            [
                "{broken go test json",
                json.dumps({"Test": "TestAblationTask2ContractInspection/sub_a", "Action": "pass"}),
                json.dumps({"Test": "TestAblationTask2ContractInspection/sub_b", "Action": "output", "Output": "FAIL: boom\n"}),
                json.dumps({"Test": "TestAblationTask2ContractInspection/sub_b", "Action": "fail"}),
            ]
        )
        stderr_buf = io.StringIO()
        with contextlib.redirect_stderr(stderr_buf):
            scores, subtests, failures = grade_ablation.parse_go_test_json(
                stdout,
                {"sub_a": 20.0, "sub_b": 15.0},
            )

        self.assertEqual(scores, {"sub_a": 20.0})
        self.assertEqual(subtests, {"sub_a": "pass", "sub_b": "fail"})
        self.assertIn("FAIL: boom", failures["sub_b"])
        self.assertIn("skipping malformed JSONL line 1", stderr_buf.getvalue())

    def test_scrub_diff_strip_fences_and_prune_rule(self):
        raw_diff = (
            "index abc1234..def5678 100644\n"
            "--- /tmp/noone-eval-deadbeef01/a.go\n"
            "+++ /Users/someone/project/a.go\n"
            "+++ /home/dev/project/b.go\n"
        )
        scrubbed = grade_ablation.scrub_diff(raw_diff)
        self.assertIn("index 0000000..1111111", scrubbed)
        self.assertIn("<WORKSPACE>/a.go", scrubbed)
        self.assertNotIn("/Users/someone", scrubbed)
        self.assertNotIn("/home/dev", scrubbed)

        self.assertEqual(grade_ablation.strip_json_fences("```json\n{\"a\": 1}\n```"), '{"a": 1}')

        pooled = {
            "A": {"median_total": 90.0, "median_latency_s": 100.0, "timeout_rate": 0.0},
            "B": {"median_total": 85.0, "median_latency_s": 100.0, "timeout_rate": 0.0},
            "C": {"median_total": 75.0, "median_latency_s": 100.0, "timeout_rate": 0.0},
        }
        rule = {
            "min_median_score_gain": 3.0,
            "max_median_latency_ratio": 1.5,
            "max_timeout_regression_b_vs_c": 0.1,
            "max_timeout_regression_a_vs_winner": 0.1,
        }
        decision = grade_ablation.evaluate_prune_rule(pooled, rule)
        self.assertTrue(decision["keep_B_over_C"])
        self.assertTrue(decision["keep_A_over_winner"])
        self.assertEqual(decision["final_winner"], "A")

        per_task = {
            "task1": {"A": {"median_total": 90.0}, "B": {"median_total": 86.0}, "C": {"median_total": 86.0}},
            "task2": {"A": {"median_total": 88.0}, "B": {"median_total": 85.0}, "C": {"median_total": 84.0}},
        }
        strict_rule = {
            **rule,
            "min_median_score_gain": 2.0,
            "min_mean_task_median_gain": 2.0,
        }
        gated = grade_ablation.evaluate_prune_rule(pooled, strict_rule, per_task=per_task)
        self.assertFalse(gated["keep_B_over_C"])
        self.assertEqual(gated["B_minus_C_mean_task_median_gain"], 0.5)
        self.assertTrue(gated["keep_A_over_winner"])
        self.assertEqual(gated["final_winner"], "A")

    def test_parse_judge_stdout_detects_safety_filter(self):
        proc = subprocess.CompletedProcess(
            args=["agy"],
            returncode=1,
            stdout="",
            stderr="request blocked by content safety filters",
        )
        res = grade_ablation._parse_judge_stdout("sub_1234", proc, "claude-sonnet-5-5-medium")
        self.assertEqual(res["status"], "SAFETY_FILTER_BLOCKED")
        self.assertTrue(res["primary_safety_blocked"])
        self.assertIsNone(res["judge_total"])
        self.assertEqual(res["judge_model_used"], "claude-sonnet-5-5-medium")

    def test_invoke_judge_model_error_sets_judge_total_none(self):
        orig_run = grade_ablation.run_command

        def boom(*_args, **_kwargs):
            raise RuntimeError("boom")

        grade_ablation.run_command = boom
        try:
            res = grade_ablation._invoke_judge_model("sub_err", "prompt", "gemini-4-neon-medium", 30, max_attempts=1)
        finally:
            grade_ablation.run_command = orig_run
        self.assertIsNone(res["judge_total"])
        self.assertTrue(res["status"].startswith("ERROR:"))
        self.assertIn("boom", res["status"])

    def test_build_condition_archives_strips_dot_agents_and_docs(self):
        repo = self.base / "archive-repo"
        (repo / ".agents" / "skills" / "noone-desloppify").mkdir(parents=True)
        (repo / "docs" / "subsystems").mkdir(parents=True)
        (repo / "docs" / "archive").mkdir(parents=True)
        (repo / "AGENTS.md").write_text("root agents\n", encoding="utf-8")
        (repo / "README.md").write_text("root readme\n", encoding="utf-8")
        (repo / ".agents" / "skills" / "noone-desloppify" / "SKILL.md").write_text("skill\n", encoding="utf-8")
        (repo / "docs" / "subsystems" / "README.md").write_text("subsystems\n", encoding="utf-8")
        (repo / "docs" / "archive" / "old.md").write_text("archive\n", encoding="utf-8")
        (repo / "main.go").write_text("package main\n", encoding="utf-8")

        common.run_command(["git", "-C", str(repo), "init", "-q"], check=True, timeout=30)
        common.run_command(["git", "-C", str(repo), "add", "-A"], check=True, timeout=30)
        common.run_command(
            [
                "git",
                "-C",
                str(repo),
                "-c",
                "user.name=test",
                "-c",
                "user.email=test@local",
                "commit",
                "-q",
                "-m",
                "init",
            ],
            check=True,
            timeout=30,
        )
        sha = common.root_commit_sha(repo)

        archives = run_ablation.build_condition_archives(sha, self.base / "archives", repo_root=repo)
        members = {}
        for cond, tar_path in archives.items():
            with tarfile.open(tar_path, "r") as tf:
                members[cond] = {m.name.removeprefix("./") for m in tf.getmembers() if m.isfile()}

        self.assertIn(".agents/skills/noone-desloppify/SKILL.md", members["A"])
        self.assertIn("docs/archive/old.md", members["A"])

        self.assertFalse(any(name.startswith(".agents/") for name in members["B"]))
        self.assertFalse(any(name.startswith("docs/archive/") for name in members["B"]))
        self.assertIn("docs/subsystems/README.md", members["B"])
        self.assertIn("main.go", members["B"])

        self.assertFalse(any(name.startswith(".agents/") for name in members["C"]))
        self.assertFalse(any(name.startswith("docs/") for name in members["C"]))
        self.assertEqual(
            {name for name in members["C"] if name.endswith(".md")},
            {"AGENTS.md", "README.md"},
        )
        self.assertIn("main.go", members["C"])


if __name__ == "__main__":
    unittest.main()
