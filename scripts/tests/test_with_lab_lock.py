import contextlib
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parent.parent / "with_lab_lock.py"


@contextlib.contextmanager
def locked_process(root):
    env = os.environ.copy()
    env["NOONE_LAB_LOCK_FILE"] = str(root / "test.lock")
    proc = subprocess.Popen(
        [sys.executable, "-I", str(SCRIPT), "--hold"],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        env=env,
    )
    try:
        assert proc.stdout is not None
        if proc.stdout.readline() != b"locked\n":
            raise AssertionError(proc.stderr.read().decode())
        yield proc
    finally:
        if proc.poll() is None:
            proc.stdin.close()
        proc.wait(timeout=10)
        proc.stdout.close()
        proc.stderr.close()


class LabLockTest(unittest.TestCase):
    def test_second_process_waits_until_first_releases(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            with locked_process(root) as first:
                env = os.environ.copy()
                env["NOONE_LAB_LOCK_FILE"] = str(root / "test.lock")
                marker = root / "marker"
                second = subprocess.Popen(
                    [
                        sys.executable,
                        "-I",
                        str(SCRIPT),
                        "--",
                        sys.executable,
                        "-I",
                        "-c",
                        "import pathlib, sys; pathlib.Path(sys.argv[1]).write_text('acquired')",
                        str(marker),
                    ],
                    env=env,
                )
                self.assertIsNone(second.poll())
                self.assertFalse(marker.exists())
                first.stdin.close()
                self.assertEqual(first.wait(timeout=10), 0)
                self.assertEqual(second.wait(timeout=10), 0)
                self.assertEqual(marker.read_text(), "acquired")

    def test_command_failure_preserves_exit_code(self):
        with tempfile.TemporaryDirectory() as tmp:
            env = os.environ.copy()
            env["NOONE_LAB_LOCK_FILE"] = str(Path(tmp) / "test.lock")
            result = subprocess.run(
                [sys.executable, "-I", str(SCRIPT), "--", sys.executable, "-I", "-c", "raise SystemExit(7)"],
                env=env,
                check=False,
            )
            self.assertEqual(result.returncode, 7)

    def test_playwright_config_marks_worker_as_lock_owner(self):
        config = SCRIPT.parent.parent / "e2e" / "playwright.config.ts"
        self.assertIn("process.env.NOONE_LAB_LOCK_HELD = '1';", config.read_text())

    def test_owner_exit_releases_lock(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            env = os.environ.copy()
            env["NOONE_LAB_LOCK_FILE"] = str(root / "test.lock")
            owner = subprocess.Popen(
                [sys.executable, "-I", str(SCRIPT), "--hold"],
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                env=env,
            )
            self.assertEqual(owner.stdout.readline(), b"locked\n")
            owner.terminate()
            owner.wait(timeout=10)
            owner.stdout.close()
            owner.stdin.close()
            result = subprocess.run(
                [sys.executable, "-I", str(SCRIPT), "--", sys.executable, "-I", "-c", "pass"],
                env=env,
                timeout=10,
                check=False,
            )
            self.assertEqual(result.returncode, 0)


if __name__ == "__main__":
    unittest.main()
