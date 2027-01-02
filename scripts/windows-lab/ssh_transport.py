from __future__ import annotations

import base64
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
import secrets
import socket
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path

_SCRIPT_DIR = str(Path(__file__).resolve().parent)
if _SCRIPT_DIR not in sys.path:
    sys.path.insert(0, _SCRIPT_DIR)

from lab_manifest import (
    KNOWN_HOSTS_PATH,
    LabConfig,
    LabError,
    REPO_ROOT,
    SCRIPT_DIR,
    UPLOAD_HASH_PREFIX,
    atomic_write_text,
    ensure_state_dirs,
    normalize_output,
    ps_quote,
    remote_path,
    tunneled_manifest,
)


class RemoteLab:
    def __init__(self, config: LabConfig):
        self.config = config
        self.env = None
        self.temp_dir = None

    def __enter__(self):
        ensure_state_dirs()
        self.temp_dir = tempfile.TemporaryDirectory(prefix="noone-winlab-")
        askpass = Path(self.temp_dir.name) / "askpass.sh"
        atomic_write_text(
            askpass,
            "#!/bin/sh\nprintf '%s\\n' \"$NOONE_WINDOWS_LAB_SSH_PASSWORD\"\n",
        )
        askpass.chmod(0o700)
        self.env = os.environ.copy()
        self.env["SSH_ASKPASS"] = str(askpass)
        self.env["SSH_ASKPASS_REQUIRE"] = "force"
        self.env["DISPLAY"] = self.env.get("DISPLAY", ":0")
        self.env["NOONE_WINDOWS_LAB_SSH_PASSWORD"] = self.config.password
        self.env["SSH_AUTH_SOCK"] = ""
        return self

    def __exit__(self, exc_type, exc, tb):
        if self.temp_dir is not None:
            self.temp_dir.cleanup()
            self.temp_dir = None
        self.env = None

    def ssh_options(self) -> list[str]:
        return [
            "ssh",
            "-T",
            "-o",
            "BatchMode=no",
            "-o",
            "ConnectTimeout=15",
            "-o",
            "ServerAliveInterval=30",
            "-o",
            "ServerAliveCountMax=6",
            "-o",
            "StrictHostKeyChecking=accept-new",
            "-o",
            f"UserKnownHostsFile={KNOWN_HOSTS_PATH}",
            "-o",
            "PreferredAuthentications=password,keyboard-interactive",
            "-o",
            "PubkeyAuthentication=no",
            "-o",
            "NumberOfPasswordPrompts=1",
            "-o",
            "RemoteCommand=none",
            "-o",
            "RequestTTY=no",
        ]

    def _ssh_command(
        self,
        host: str,
        remote_command: str,
        *,
        extra_ssh_args: list[str] | None = None,
    ) -> list[str]:
        return [
            *self.ssh_options(),
            *(extra_ssh_args or []),
            f"{self.config.user}@{host}",
            remote_command,
        ]

    def run_powershell(
        self,
        host: str,
        script: str,
        *,
        input_text: str | None = None,
        extra_ssh_args: list[str] | None = None,
        timeout: int = 120,
    ) -> tuple[str, str]:
        wrapper = (
            "$ErrorActionPreference='Stop'\n"
            "$ProgressPreference='SilentlyContinue'\n"
            "[Console]::OutputEncoding=New-Object System.Text.UTF8Encoding($false)\n"
            + script
        )
        encoded = base64.b64encode(wrapper.encode("utf-16le")).decode("ascii")
        remote_command = (
            "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass "
            f"-EncodedCommand {encoded}"
        )
        command = self._ssh_command(host, remote_command, extra_ssh_args=extra_ssh_args)
        run_kwargs = {
            "capture_output": True,
            "text": True,
            "errors": "replace",
            "env": self.env,
            "cwd": str(REPO_ROOT),
            "timeout": timeout,
        }
        if input_text is None:
            run_kwargs["stdin"] = subprocess.DEVNULL
        else:
            run_kwargs["input"] = input_text
        try:
            proc = subprocess.run(command, **run_kwargs)
        except subprocess.TimeoutExpired as exc:
            raise LabError(f"SSH command timed out after {timeout}s on {host}") from exc
        stdout = normalize_output(proc.stdout or "")
        stderr = normalize_output(proc.stderr or "")
        if proc.returncode != 0:
            detail = "\n".join(part for part in (stdout.strip(), stderr.strip()) if part)
            raise LabError(f"remote command failed on {host} with exit code {proc.returncode}:\n{detail[-6000:]}")
        return stdout, stderr

    def _upload_stream(
        self,
        host: str,
        destination: str,
        size: int,
        expected_hash: str,
        write_body,
        *,
        timeout: int,
    ) -> None:
        token = secrets.token_urlsafe(24)

        class UploadHandler(BaseHTTPRequestHandler):
            def do_GET(self):
                if self.path != "/" + token:
                    self.send_error(404)
                    return
                self.send_response(200)
                self.send_header("Content-Type", "application/octet-stream")
                self.send_header("Content-Length", str(size))
                self.end_headers()
                try:
                    write_body(self.wfile)
                except (BrokenPipeError, ConnectionResetError):
                    return

            def log_message(self, format, *args):
                return

        server = ThreadingHTTPServer(("127.0.0.1", 0), UploadHandler)
        server.daemon_threads = True
        server_thread = threading.Thread(target=server.serve_forever, daemon=True)
        server_thread.start()
        stdout = ""
        try:
            stdout = self._download_over_reverse_tunnel(
                host, destination, token, server.server_port, timeout=timeout
            )
        finally:
            server.shutdown()
            server.server_close()

        hashes = [
            line[len(UPLOAD_HASH_PREFIX) :].strip().lower()
            for line in normalize_output(stdout).splitlines()
            if line.startswith(UPLOAD_HASH_PREFIX)
        ]
        if not hashes or hashes[-1] != expected_hash:
            received = hashes[-1] if hashes else "missing"
            raise LabError(
                f"upload checksum mismatch for {host}:{destination}; expected {expected_hash}, received {received}"
            )

    def _download_over_reverse_tunnel(
        self,
        host: str,
        destination: str,
        token: str,
        local_port: int,
        *,
        timeout: int,
    ) -> str:
        for attempt in range(4):
            remote_port = 50000 + secrets.randbelow(14000)
            url = f"http://127.0.0.1:{remote_port}/{token}"
            script = f"""
$path={ps_quote(destination)}
$parent=Split-Path -Parent $path
if ($parent) {{ New-Item -ItemType Directory -Path $parent -Force | Out-Null }}
$client=New-Object System.Net.WebClient
$client.Proxy=$null
try {{ $client.DownloadFile({ps_quote(url)},$path) }} finally {{ $client.Dispose() }}
$hash=(Get-FileHash -Algorithm SHA256 -Path $path).Hash.ToLowerInvariant()
Write-Output ({ps_quote(UPLOAD_HASH_PREFIX)} + $hash)
"""
            try:
                stdout, _ = self.run_powershell(
                    host,
                    script,
                    extra_ssh_args=[
                        "-o",
                        "ExitOnForwardFailure=yes",
                        "-R",
                        f"127.0.0.1:{remote_port}:127.0.0.1:{local_port}",
                    ],
                    timeout=timeout,
                )
                return stdout
            except LabError as exc:
                if attempt < 3 and "remote port forwarding failed" in str(exc).lower():
                    continue
                raise
        raise LabError(f"failed to establish reverse tunnel upload to {host}:{destination}")

    def upload_bytes(self, host: str, destination: str, content: bytes, *, timeout: int = 180) -> None:
        self._upload_stream(
            host,
            destination,
            len(content),
            hashlib.sha256(content).hexdigest(),
            lambda wfile: wfile.write(content),
            timeout=timeout,
        )

    def upload_file(self, host: str, destination: str, source: Path, *, timeout: int = 600) -> None:
        digest = hashlib.sha256()
        size = 0
        with source.open("rb") as handle:
            for chunk in iter(lambda: handle.read(1024 * 1024), b""):
                digest.update(chunk)
                size += len(chunk)

        def write_body(wfile) -> None:
            with source.open("rb") as handle:
                for chunk in iter(lambda: handle.read(1024 * 1024), b""):
                    wfile.write(chunk)

        self._upload_stream(host, destination, size, digest.hexdigest(), write_body, timeout=timeout)

    def run_ps1(self, host: str, script_name: str, arguments: list[str], *, timeout: int = 300) -> tuple[str, str]:
        call = f"& {ps_quote(remote_path('scripts', script_name))}"
        if arguments:
            call += " " + " ".join(arguments)
        return self.run_powershell(host, call, timeout=timeout)


def upload_scripts(lab: RemoteLab, host: str, names: list[str]) -> None:
    for name in names:
        source = SCRIPT_DIR / name
        if not source.is_file():
            raise LabError(f"missing local lab script: {source}")
        lab.upload_bytes(host, remote_path("scripts", name), source.read_bytes())


def tcp_connectable(host: str, port: int, timeout: float = 2.0) -> bool:
    try:
        with socket.create_connection((host, port), timeout=timeout):
            return True
    except OSError:
        return False


def allocate_loopback_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
        listener.bind(("127.0.0.1", 0))
        return int(listener.getsockname()[1])


def format_tunnel_destination(host: str, port: int) -> str:
    if ":" in host and not host.startswith("["):
        return f"[{host}]:{port}"
    return f"{host}:{port}"


def wait_for_loopback_tunnels(processes: list[subprocess.Popen], ports: list[int], timeout: float = 20.0) -> None:
    pending = set(ports)
    deadline = time.monotonic() + timeout
    while pending and time.monotonic() < deadline:
        for process in processes:
            if process.poll() is not None:
                raise LabError(f"SSH tunnel exited before becoming ready with code {process.returncode}")
        for port in list(pending):
            if tcp_connectable("127.0.0.1", port, timeout=0.5):
                pending.remove(port)
        if pending:
            time.sleep(0.2)
    if pending:
        raise LabError("SSH tunnels did not become ready: " + ", ".join(str(port) for port in sorted(pending)))


def start_site_tunnels(lab: RemoteLab, manifest: dict) -> tuple[dict, list[subprocess.Popen]]:
    sites = manifest.get("sites") or []
    local_ports: dict[str, int] = {}
    by_host: dict[str, list[dict]] = {}
    for site in sites:
        local_ports[site["id"]] = allocate_loopback_port()
        by_host.setdefault(str(site["host"]), []).append(site)

    processes: list[subprocess.Popen] = []
    for host, host_sites in by_host.items():
        forwards: list[str] = []
        for site in host_sites:
            forwards.extend(
                [
                    "-L",
                    (
                        f"127.0.0.1:{local_ports[site['id']]}:"
                        f"{format_tunnel_destination(str(site['host']), int(site['port']))}"
                    ),
                ]
            )
        command = [
            *lab.ssh_options(),
            "-N",
            "-o",
            "ExitOnForwardFailure=yes",
            *forwards,
            f"{lab.config.user}@{host}",
        ]
        process = subprocess.Popen(
            command,
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            env=lab.env,
            cwd=str(REPO_ROOT),
        )
        processes.append(process)

    wait_for_loopback_tunnels(processes, list(local_ports.values()))
    return tunneled_manifest(manifest, local_ports), processes


def stop_process(process: subprocess.Popen) -> None:
    if process.poll() is not None:
        return
    process.terminate()
    try:
        process.wait(timeout=5)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait(timeout=5)
