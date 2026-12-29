import http.server
import os
import socketserver
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
SCRIPT = REPO_ROOT / "scripts" / "ci-apt-install.sh"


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
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    return server, f"http://127.0.0.1:{server.server_port}/"


class CiAptInstallTests(unittest.TestCase):
    def test_prepare_rotates_throttled_primary_mirror_to_fast_mirror(self):
        slow_srv, slow_url = _start_mirror_server(delay_per_chunk=0.25, chunk_size=4096, total_size=262144)
        fast_srv, fast_url = _start_mirror_server(delay_per_chunk=0.0, chunk_size=65536, total_size=262144)
        try:
            with tempfile.TemporaryDirectory(prefix="ci-apt-prepare-") as tmp:
                tmp_path = Path(tmp)
                mirrors_file = tmp_path / "apt-mirrors.txt"
                conf_dir = tmp_path / "apt.conf.d"
                conf_dir.mkdir()
                conf_file = conf_dir / "99-noone-ci"
                state_dir = tmp_path / "state"
                mirrors_file.write_text(f"{slow_url}\n{fast_url}\n", encoding="utf-8")

                env = os.environ.copy()
                env.update(
                    {
                        "NOONE_CI_APT_MIRRORS_FILE": str(mirrors_file),
                        "NOONE_CI_APT_CONF_FILE": str(conf_file),
                        "NOONE_CI_APT_STATE_DIR": str(state_dir),
                        "NOONE_CI_APT_CODENAME": "resolute",
                        "NOONE_CI_APT_MIN_BYTES_PER_SEC": "200000",
                        "NOONE_CI_APT_PROBE_MAX_TIME": "2",
                        "NOONE_CI_APT_SUDO": "",
                    }
                )
                proc = subprocess.run(
                    ["bash", str(SCRIPT), "prepare"],
                    env=env,
                    capture_output=True,
                    text=True,
                    check=True,
                    timeout=30,
                )
                self.assertEqual(proc.returncode, 0)
                lines = [line.strip() for line in mirrors_file.read_text(encoding="utf-8").splitlines() if line.strip()]
                self.assertEqual(lines, [fast_url, slow_url])
                conf_text = conf_file.read_text(encoding="utf-8")
                self.assertIn('Acquire::Retries "3";', conf_text)
                self.assertIn('Acquire::http::Pipeline-Depth "0";', conf_text)
        finally:
            slow_srv.shutdown()
            slow_srv.server_close()
            fast_srv.shutdown()
            fast_srv.server_close()

    def test_command_timeout_rotates_mirror_and_succeeds_on_retry(self):
        fast_srv_a, url_a = _start_mirror_server(delay_per_chunk=0.0, chunk_size=65536, total_size=262144)
        fast_srv_b, url_b = _start_mirror_server(delay_per_chunk=0.0, chunk_size=65536, total_size=262144)
        try:
            with tempfile.TemporaryDirectory(prefix="ci-apt-cmd-") as tmp:
                tmp_path = Path(tmp)
                mirrors_file = tmp_path / "apt-mirrors.txt"
                conf_dir = tmp_path / "apt.conf.d"
                conf_dir.mkdir()
                state_dir = tmp_path / "state"
                mirrors_file.write_text(f"{url_a}\n{url_b}\n", encoding="utf-8")

                probe_script = tmp_path / "mirror_sensitive_cmd.py"
                probe_script.write_text(
                    "import sys, time\n"
                    "from pathlib import Path\n"
                    "top = Path(sys.argv[1]).read_text(encoding='utf-8').splitlines()[0].strip()\n"
                    "if top == sys.argv[2]:\n"
                    "    time.sleep(5)\n"
                    "    sys.exit(1)\n"
                    "sys.exit(0)\n",
                    encoding="utf-8",
                )

                env = os.environ.copy()
                env.update(
                    {
                        "NOONE_CI_APT_MIRRORS_FILE": str(mirrors_file),
                        "NOONE_CI_APT_CONF_FILE": str(conf_dir / "99-noone-ci"),
                        "NOONE_CI_APT_STATE_DIR": str(state_dir),
                        "NOONE_CI_APT_CODENAME": "resolute",
                        "NOONE_CI_APT_MIN_BYTES_PER_SEC": "100000",
                        "NOONE_CI_APT_PROBE_MAX_TIME": "2",
                        "NOONE_CI_APT_SUDO": "",
                        "NOONE_CI_APT_SKIP_UPDATE": "1",
                    }
                )
                proc = subprocess.run(
                    [
                        "bash",
                        str(SCRIPT),
                        "command",
                        "1",
                        sys.executable,
                        str(probe_script),
                        str(mirrors_file),
                        url_a,
                    ],
                    env=env,
                    capture_output=True,
                    text=True,
                    timeout=30,
                )
                self.assertEqual(proc.returncode, 0, msg=proc.stderr)
                lines = [line.strip() for line in mirrors_file.read_text(encoding="utf-8").splitlines() if line.strip()]
                self.assertEqual(lines, [url_b, url_a])
        finally:
            fast_srv_a.shutdown()
            fast_srv_a.server_close()
            fast_srv_b.shutdown()
            fast_srv_b.server_close()

    def test_prepare_handles_tab_priority_metadata_and_reassigns_priorities(self):
        slow_srv, slow_url = _start_mirror_server(delay_per_chunk=0.25, chunk_size=4096, total_size=262144)
        fast_srv, fast_url = _start_mirror_server(delay_per_chunk=0.0, chunk_size=65536, total_size=262144)
        backup_srv, backup_url = _start_mirror_server(delay_per_chunk=0.0, chunk_size=65536, total_size=262144)
        try:
            with tempfile.TemporaryDirectory(prefix="ci-apt-prio-") as tmp:
                tmp_path = Path(tmp)
                mirrors_file = tmp_path / "apt-mirrors.txt"
                conf_dir = tmp_path / "apt.conf.d"
                conf_dir.mkdir()
                conf_file = conf_dir / "99-noone-ci"
                state_dir = tmp_path / "state"
                mirrors_file.write_text(
                    f"{slow_url}\tpriority:1\n{fast_url}\tpriority:2 type:deb\n",
                    encoding="utf-8",
                )

                env = os.environ.copy()
                env.update(
                    {
                        "NOONE_CI_APT_MIRRORS_FILE": str(mirrors_file),
                        "NOONE_CI_APT_CONF_FILE": str(conf_file),
                        "NOONE_CI_APT_STATE_DIR": str(state_dir),
                        "NOONE_CI_APT_CODENAME": "resolute",
                        "NOONE_CI_APT_MIN_BYTES_PER_SEC": "200000",
                        "NOONE_CI_APT_PROBE_MAX_TIME": "2",
                        "NOONE_CI_APT_FALLBACK_MIRRORS": f"{slow_url.rstrip('/')} {backup_url}",
                        "NOONE_CI_APT_SUDO": "",
                    }
                )
                proc = subprocess.run(
                    ["bash", str(SCRIPT), "prepare"],
                    env=env,
                    capture_output=True,
                    text=True,
                    timeout=30,
                )
                self.assertEqual(proc.returncode, 0, msg=proc.stderr)
                self.assertNotIn("curl: (3)", proc.stderr)
                lines = [line.rstrip("\r\n") for line in mirrors_file.read_text(encoding="utf-8").splitlines() if line.strip()]
                self.assertEqual(
                    lines,
                    [
                        f"{fast_url}\tpriority:1 type:deb",
                        f"{backup_url}\tpriority:2",
                        f"{slow_url}\tpriority:3",
                    ],
                )
        finally:
            slow_srv.shutdown()
            slow_srv.server_close()
            fast_srv.shutdown()
            fast_srv.server_close()
            backup_srv.shutdown()
            backup_srv.server_close()

    def test_packages_runs_timeout_with_sudo_and_rotates_when_apt_update_fails(self):
        fast_srv_a, url_a = _start_mirror_server(delay_per_chunk=0.0, chunk_size=65536, total_size=262144)
        fast_srv_b, url_b = _start_mirror_server(delay_per_chunk=0.0, chunk_size=65536, total_size=262144)
        try:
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
                    f"{url_a}\tpriority:1\n{url_b}\tpriority:2\n",
                    encoding="utf-8",
                )

                sudo_bin = bin_dir / "sudo"
                sudo_bin.write_text("#!/usr/bin/env bash\nexec \"$@\"\n", encoding="utf-8")
                sudo_bin.chmod(0o755)

                apt_get_bin = bin_dir / "apt-get"
                apt_get_bin.write_text(
                    f"#!{sys.executable}\n"
                    "import os, sys\n"
                    "from pathlib import Path\n"
                    "mirrors = Path(os.environ['NOONE_CI_APT_MIRRORS_FILE']).read_text(encoding='utf-8').splitlines()\n"
                    "top = mirrors[0].split()[0] if mirrors else ''\n"
                    "log = Path(os.environ['TEST_APT_LOG'])\n"
                    "subcmd = sys.argv[1] if len(sys.argv) > 1 else ''\n"
                    "if subcmd == 'update':\n"
                    "    if top == os.environ['TEST_FAIL_URL']:\n"
                    "        with log.open('a', encoding='utf-8') as f:\n"
                    "            f.write('update-fail\\n')\n"
                    "        sys.exit(100)\n"
                    "    with log.open('a', encoding='utf-8') as f:\n"
                    "        f.write('update-ok\\n')\n"
                    "    sys.exit(0)\n"
                    "with log.open('a', encoding='utf-8') as f:\n"
                    "    f.write('install-ok:' + ' '.join(sys.argv[1:]) + '\\n')\n"
                    "sys.exit(0)\n",
                    encoding="utf-8",
                )
                apt_get_bin.chmod(0o755)

                env = os.environ.copy()
                env.update(
                    {
                        "PATH": f"{bin_dir}:{env.get('PATH', '')}",
                        "NOONE_CI_APT_MIRRORS_FILE": str(mirrors_file),
                        "NOONE_CI_APT_CONF_FILE": str(conf_dir / "99-noone-ci"),
                        "NOONE_CI_APT_STATE_DIR": str(state_dir),
                        "NOONE_CI_APT_CODENAME": "resolute",
                        "NOONE_CI_APT_MIN_BYTES_PER_SEC": "100000",
                        "NOONE_CI_APT_PROBE_MAX_TIME": "2",
                        "NOONE_CI_APT_SUDO": "sudo",
                        "TEST_APT_LOG": str(log_file),
                        "TEST_FAIL_URL": url_a,
                    }
                )
                proc = subprocess.run(
                    ["bash", str(SCRIPT), "packages", "php-cli", "sqlite3"],
                    env=env,
                    capture_output=True,
                    text=True,
                    timeout=30,
                )
                self.assertEqual(proc.returncode, 0, msg=proc.stderr)
                lines = [line.rstrip("\r\n") for line in mirrors_file.read_text(encoding="utf-8").splitlines() if line.strip()]
                self.assertEqual(lines, [f"{url_b}\tpriority:1", f"{url_a}\tpriority:2"])
                events = log_file.read_text(encoding="utf-8").splitlines()
                self.assertEqual(
                    events,
                    [
                        "update-fail",
                        "update-ok",
                        "install-ok:install -y --no-install-recommends php-cli sqlite3",
                    ],
                )
        finally:
            fast_srv_a.shutdown()
            fast_srv_a.server_close()
            fast_srv_b.shutdown()
            fast_srv_b.server_close()


if __name__ == "__main__":
    unittest.main()
