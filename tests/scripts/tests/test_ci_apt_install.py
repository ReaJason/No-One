from concurrent.futures import ThreadPoolExecutor
import http.server
import os
from pathlib import Path
import socketserver
import subprocess
import tempfile
import threading
import time
import unittest

REPO_ROOT = Path(__file__).resolve().parents[3]
SCRIPT = REPO_ROOT / "packaging" / "scripts" / "ci-apt-install.sh"


class _ThreadedHTTPServer(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True
    allow_reuse_address = True


def _start_mirror_server(*, delay_per_chunk: float, chunk_size: int, total_size: int):
    payload = b"A" * total_size

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path not in ("/dists/resolute/main/binary-amd64/Packages.xz", "/ls-lR.gz"):
                self.send_response(404)
                self.end_headers()
                return
            start = 0
            end = len(payload) - 1
            status = 200
            range_header = self.headers.get("Range", "")
            if range_header.startswith("bytes="):
                bounds = range_header[len("bytes=") :].split("-", 1)
                start = int(bounds[0]) if bounds[0] else 0
                if len(bounds) > 1 and bounds[1]:
                    end = min(int(bounds[1]), len(payload) - 1)
                status = 206
            body = payload[start : end + 1]
            self.send_response(status)
            self.send_header("Content-Length", str(len(body)))
            if status == 206:
                self.send_header("Content-Range", f"bytes {start}-{end}/{len(payload)}")
            self.end_headers()
            try:
                for offset in range(0, len(body), chunk_size):
                    self.wfile.write(body[offset : offset + chunk_size])
                    self.wfile.flush()
                    if delay_per_chunk > 0:
                        time.sleep(delay_per_chunk)
            except (BrokenPipeError, ConnectionResetError):
                return

        def log_message(self, format, *args):
            return

    server = _ThreadedHTTPServer(("127.0.0.1", 0), Handler)
    thread = threading.Thread(
        target=server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True
    )
    thread.start()
    return server, f"http://127.0.0.1:{server.server_port}/"


def _base_env(*, mirrors_file: Path, conf_file: Path, state_dir: Path) -> dict[str, str]:
    env = os.environ.copy()
    env.pop("BASH_ENV", None)
    env.update(
        {
            "NOONE_CI_APT_MIRRORS_FILE": str(mirrors_file),
            "NOONE_CI_APT_CONF_FILE": str(conf_file),
            "NOONE_CI_APT_STATE_DIR": str(state_dir),
            "NOONE_CI_APT_CODENAME": "resolute",
            "NOONE_CI_APT_MIN_BYTES_PER_SEC": "200000",
            "NOONE_CI_APT_PROBE_MAX_TIME": "1",
            "NOONE_CI_APT_SUDO": "",
            "NOONE_APT_RETRY_SLEEP": "0",
        }
    )
    return env


def _scenario_prepare_rotates(slow_url: str, fast_url_a: str) -> dict[str, object]:
    with tempfile.TemporaryDirectory(prefix="ci-apt-prepare-") as tmp:
        tmp_path = Path(tmp)
        mirrors_file = tmp_path / "apt-mirrors.txt"
        conf_dir = tmp_path / "apt.conf.d"
        conf_dir.mkdir()
        conf_file = conf_dir / "99-noone-ci"
        state_dir = tmp_path / "state"
        mirrors_file.write_text(f"{slow_url}\n{fast_url_a}\n", encoding="utf-8")

        env = _base_env(mirrors_file=mirrors_file, conf_file=conf_file, state_dir=state_dir)
        proc = subprocess.run(
            ["bash", str(SCRIPT), "prepare"],
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
        )
        lines = [
            line.strip()
            for line in mirrors_file.read_text(encoding="utf-8").splitlines()
            if line.strip()
        ]
        conf_text = conf_file.read_text(encoding="utf-8")
        return {"proc": proc, "lines": lines, "conf_text": conf_text}


def _scenario_command_timeout(fast_url_a: str, fast_url_b: str) -> dict[str, object]:
    with tempfile.TemporaryDirectory(prefix="ci-apt-cmd-") as tmp:
        tmp_path = Path(tmp)
        mirrors_file = tmp_path / "apt-mirrors.txt"
        conf_dir = tmp_path / "apt.conf.d"
        conf_dir.mkdir()
        state_dir = tmp_path / "state"
        mirrors_file.write_text(f"{fast_url_a}\n{fast_url_b}\n", encoding="utf-8")

        probe_script = tmp_path / "mirror_sensitive_cmd.sh"
        probe_script.write_text(
            "#!/usr/bin/env bash\n"
            "IFS=$' \\t\\r\\n' read -r top _ < \"$1\"\n"
            "if [ \"$top\" = \"$2\" ]; then\n"
            "  sleep 2\n"
            "  exit 1\n"
            "fi\n"
            "exit 0\n",
            encoding="utf-8",
        )
        probe_script.chmod(0o755)

        env = _base_env(
            mirrors_file=mirrors_file,
            conf_file=conf_dir / "99-noone-ci",
            state_dir=state_dir,
        )
        env["NOONE_CI_APT_MIN_BYTES_PER_SEC"] = "100000"
        env["NOONE_CI_APT_SKIP_UPDATE"] = "1"
        proc = subprocess.run(
            [
                "bash",
                str(SCRIPT),
                "command",
                "0.05",
                "bash",
                str(probe_script),
                str(mirrors_file),
                fast_url_a,
            ],
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
        )
        lines = [
            line.strip()
            for line in mirrors_file.read_text(encoding="utf-8").splitlines()
            if line.strip()
        ]
        return {"proc": proc, "lines": lines}


def _scenario_prepare_tab_priority(
    slow_url: str, fast_url_a: str, fast_url_b: str
) -> dict[str, object]:
    with tempfile.TemporaryDirectory(prefix="ci-apt-prio-") as tmp:
        tmp_path = Path(tmp)
        mirrors_file = tmp_path / "apt-mirrors.txt"
        conf_dir = tmp_path / "apt.conf.d"
        conf_dir.mkdir()
        conf_file = conf_dir / "99-noone-ci"
        state_dir = tmp_path / "state"
        mirrors_file.write_text(
            f"{slow_url}\tpriority:1\n{fast_url_a}\tpriority:2 type:deb\n",
            encoding="utf-8",
        )

        env = _base_env(mirrors_file=mirrors_file, conf_file=conf_file, state_dir=state_dir)
        env["NOONE_CI_APT_FALLBACK_MIRRORS"] = f"{slow_url.rstrip('/')} {fast_url_b}"
        proc = subprocess.run(
            ["bash", str(SCRIPT), "prepare"],
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
        )
        lines = [
            line.rstrip("\r\n")
            for line in mirrors_file.read_text(encoding="utf-8").splitlines()
            if line.strip()
        ]
        return {"proc": proc, "lines": lines}


def _scenario_packages_sudo_rotate(fast_url_a: str, fast_url_b: str) -> dict[str, object]:
    with tempfile.TemporaryDirectory(prefix="ci-apt-pkgs-") as tmp:
        tmp_path = Path(tmp)
        mirrors_file = tmp_path / "apt-mirrors.txt"
        conf_dir = tmp_path / "apt.conf.d"
        conf_dir.mkdir()
        state_dir = tmp_path / "state"
        log_file = tmp_path / "apt.log"
        bin_dir = tmp_path / "bin"
        bin_dir.mkdir()

        mirrors_file.write_text(
            f"{fast_url_a}\tpriority:1\n{fast_url_b}\tpriority:2\n",
            encoding="utf-8",
        )

        sudo_bin = bin_dir / "sudo"
        sudo_bin.write_text('#!/usr/bin/env bash\nexec "$@"\n', encoding="utf-8")
        sudo_bin.chmod(0o755)

        apt_get_bin = bin_dir / "apt-get"
        apt_get_bin.write_text(
            "#!/usr/bin/env bash\n"
            "IFS=$' \\t\\r\\n' read -r top _ < \"$NOONE_CI_APT_MIRRORS_FILE\"\n"
            "if [ \"${1:-}\" = \"update\" ]; then\n"
            "  if [ \"$top\" = \"$TEST_FAIL_URL\" ]; then\n"
            "    printf 'update-fail\\n' >> \"$TEST_APT_LOG\"\n"
            "    exit 100\n"
            "  fi\n"
            "  printf 'update-ok\\n' >> \"$TEST_APT_LOG\"\n"
            "  exit 0\n"
            "fi\n"
            "printf 'install-ok:%s\\n' \"$*\" >> \"$TEST_APT_LOG\"\n"
            "exit 0\n",
            encoding="utf-8",
        )
        apt_get_bin.chmod(0o755)

        env = _base_env(
            mirrors_file=mirrors_file,
            conf_file=conf_dir / "99-noone-ci",
            state_dir=state_dir,
        )
        env.update(
            {
                "PATH": f"{bin_dir}:{env.get('PATH', '')}",
                "NOONE_CI_APT_MIN_BYTES_PER_SEC": "100000",
                "NOONE_CI_APT_SUDO": "sudo",
                "TEST_APT_LOG": str(log_file),
                "TEST_FAIL_URL": fast_url_a,
            }
        )
        proc = subprocess.run(
            ["bash", str(SCRIPT), "packages", "php-cli", "sqlite3"],
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
        )
        lines = [
            line.rstrip("\r\n")
            for line in mirrors_file.read_text(encoding="utf-8").splitlines()
            if line.strip()
        ]
        events = log_file.read_text(encoding="utf-8").splitlines() if log_file.exists() else []
        return {"proc": proc, "lines": lines, "events": events}


class CiAptInstallTests(unittest.TestCase):
    slow_srv = None
    slow_url = ""
    fast_srv_a = None
    fast_url_a = ""
    fast_srv_b = None
    fast_url_b = ""
    results: dict[str, dict[str, object]] = {}

    @classmethod
    def setUpClass(cls):
        cls.slow_srv, cls.slow_url = _start_mirror_server(
            delay_per_chunk=0.012, chunk_size=1024, total_size=2048
        )
        cls.fast_srv_a, cls.fast_url_a = _start_mirror_server(
            delay_per_chunk=0.0, chunk_size=65536, total_size=262144
        )
        cls.fast_srv_b, cls.fast_url_b = _start_mirror_server(
            delay_per_chunk=0.0, chunk_size=65536, total_size=262144
        )
        with ThreadPoolExecutor(max_workers=4) as pool:
            futs = {
                "prepare_rotates": pool.submit(
                    _scenario_prepare_rotates, cls.slow_url, cls.fast_url_a
                ),
                "command_timeout": pool.submit(
                    _scenario_command_timeout, cls.fast_url_a, cls.fast_url_b
                ),
                "tab_priority": pool.submit(
                    _scenario_prepare_tab_priority, cls.slow_url, cls.fast_url_a, cls.fast_url_b
                ),
                "packages_sudo": pool.submit(
                    _scenario_packages_sudo_rotate, cls.fast_url_a, cls.fast_url_b
                ),
            }
            cls.results = {k: fut.result() for k, fut in futs.items()}

    @classmethod
    def tearDownClass(cls):
        for srv in (cls.slow_srv, cls.fast_srv_a, cls.fast_srv_b):
            if srv is not None:
                srv.shutdown()
                srv.server_close()

    def test_prepare_rotates_throttled_primary_mirror_to_fast_mirror(self):
        res = self.results["prepare_rotates"]
        proc = res["proc"]
        assert isinstance(proc, subprocess.CompletedProcess)
        self.assertEqual(proc.returncode, 0, msg=proc.stderr)
        self.assertEqual(res["lines"], [self.fast_url_a, self.slow_url])
        conf_text = str(res["conf_text"])
        self.assertIn('Acquire::Retries "3";', conf_text)
        self.assertIn('Acquire::http::Pipeline-Depth "0";', conf_text)

    def test_command_timeout_rotates_mirror_and_succeeds_on_retry(self):
        res = self.results["command_timeout"]
        proc = res["proc"]
        assert isinstance(proc, subprocess.CompletedProcess)
        self.assertEqual(proc.returncode, 0, msg=proc.stderr)
        self.assertEqual(res["lines"], [self.fast_url_b, self.fast_url_a])

    def test_prepare_handles_tab_priority_metadata_and_reassigns_priorities(self):
        res = self.results["tab_priority"]
        proc = res["proc"]
        assert isinstance(proc, subprocess.CompletedProcess)
        self.assertEqual(proc.returncode, 0, msg=proc.stderr)
        self.assertNotIn("curl: (3)", proc.stderr)
        self.assertEqual(
            res["lines"],
            [
                f"{self.fast_url_a}\tpriority:1 type:deb",
                f"{self.fast_url_b}\tpriority:2",
                f"{self.slow_url}\tpriority:3",
            ],
        )

    def test_packages_runs_timeout_with_sudo_and_rotates_when_apt_update_fails(self):
        res = self.results["packages_sudo"]
        proc = res["proc"]
        assert isinstance(proc, subprocess.CompletedProcess)
        self.assertEqual(proc.returncode, 0, msg=proc.stderr)
        self.assertEqual(
            res["lines"],
            [f"{self.fast_url_b}\tpriority:1", f"{self.fast_url_a}\tpriority:2"],
        )
        self.assertEqual(
            res["events"],
            [
                "update-fail",
                "update-ok",
                "install-ok:install -y --no-install-recommends php-cli sqlite3",
            ],
        )


if __name__ == "__main__":
    unittest.main()
