#!/usr/bin/env python3

from __future__ import annotations

import argparse
import base64
import concurrent.futures
import dataclasses
import datetime
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
import re
import secrets
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
import zipfile
from pathlib import Path


REPO_ROOT = Path(__file__).resolve().parents[2]
STATE_DIR = REPO_ROOT / "build" / "windows-lab"
LOGS_DIR = STATE_DIR / "logs"
HOST_PUBLISH_DIR = STATE_DIR / "host" / "win-x64"
HOST_ZIP = STATE_DIR / "host-win-x64.zip"
MANIFEST_PATH = STATE_DIR / "manifest.json"
PROVISION_REPORT_PATH = STATE_DIR / "provision-report.json"
PREPARE_REPORT_PATH = STATE_DIR / "prepare-report.json"
KNOWN_HOSTS_PATH = STATE_DIR / "known_hosts"
SCRIPT_DIR = REPO_ROOT / "scripts" / "windows-lab"
HOST_PROJECT = REPO_ROOT / "tests" / "integration" / "testdata" / "windows_iis_host" / "NoOneIISPrivHost.csproj"
HOSTING_BUNDLE_VERSION = "8.0.34"
HOSTING_BUNDLE_URL = (
    "https://builds.dotnet.microsoft.com/dotnet/aspnetcore/Runtime/"
    f"{HOSTING_BUNDLE_VERSION}/dotnet-hosting-{HOSTING_BUNDLE_VERSION}-win.exe"
)
LOCAL_UPLOADS_DIR = STATE_DIR / "uploads"
LOCAL_HOSTING_BUNDLE = LOCAL_UPLOADS_DIR / f"dotnet-hosting-{HOSTING_BUNDLE_VERSION}-win.exe"

REMOTE_ROOT = r"C:\noone-lab"
REMOTE_SCRIPTS = REMOTE_ROOT + r"\scripts"
REMOTE_UPLOADS = REMOTE_ROOT + r"\uploads"
REMOTE_HOST_DIR = REMOTE_ROOT + r"\host\win-x64"
REMOTE_HOSTING_BUNDLE = REMOTE_UPLOADS + "\\" + LOCAL_HOSTING_BUNDLE.name

RESULT_BEGIN = "NOONE_LAB_RESULT_BEGIN"
RESULT_END = "NOONE_LAB_RESULT_END"
UPLOAD_HASH_PREFIX = "NOONE_LAB_UPLOAD_SHA256="


@dataclasses.dataclass(frozen=True)
class LabConfig:
    hosts: tuple[str, ...]
    user: str
    password: str = dataclasses.field(repr=False)


class LabError(RuntimeError):
    pass


def split_hosts(raw: str) -> list[str]:
    values = [part.strip() for part in re.split(r"[\s,]+", raw.strip()) if part.strip()]
    for value in values:
        if not re.fullmatch(r"[A-Za-z0-9._:-]+", value):
            raise LabError(f"unsupported lab host value: {value}")
    return values


def load_config() -> LabConfig:
    env_file_value = os.environ.get("NOONE_WINDOWS_LAB_ENV_FILE")
    env_file = Path(env_file_value).expanduser() if env_file_value else REPO_ROOT / "local_win_env"

    file_hosts: list[str] = []
    file_user = ""
    file_password = ""
    if env_file.exists():
        for raw_line in env_file.read_text(encoding="utf-8-sig").splitlines():
            line = raw_line.strip()
            if not line or line.startswith("#"):
                continue
            if ":" in line or "=" in line:
                colon = line.find(":")
                equals = line.find("=")
                if colon < 0:
                    separator = "="
                elif equals < 0:
                    separator = ":"
                else:
                    separator = ":" if colon < equals else "="
                key, value = line.split(separator, 1)
                key = key.strip().lower()
                value = value.strip()
                if key in ("host", "hosts"):
                    file_hosts.extend(split_hosts(value))
                elif key in ("user", "username"):
                    file_user = value
                elif key in ("password", "pass"):
                    file_password = value
                continue
            file_hosts.extend(split_hosts(line))

    env_hosts = split_hosts(os.environ.get("NOONE_WINDOWS_LAB_HOSTS", ""))
    hosts = env_hosts or file_hosts
    user = os.environ.get("NOONE_WINDOWS_LAB_USER", "").strip() or file_user
    password = os.environ.get("NOONE_WINDOWS_LAB_PASSWORD", "") or file_password
    if not hosts:
        raise LabError("no Windows lab hosts found; set NOONE_WINDOWS_LAB_HOSTS or populate local_win_env")
    if not user:
        raise LabError("Windows lab user is missing; set NOONE_WINDOWS_LAB_USER or populate local_win_env")
    if not password:
        raise LabError("Windows lab password is missing; set NOONE_WINDOWS_LAB_PASSWORD or populate local_win_env")
    return LabConfig(hosts=tuple(hosts), user=user, password=password)


def ps_quote(value: object) -> str:
    return "'" + str(value).replace("'", "''") + "'"


def remote_path(*parts: str) -> str:
    return "\\".join((REMOTE_ROOT, *parts))


def ensure_state_dirs() -> None:
    LOGS_DIR.mkdir(parents=True, exist_ok=True)


def write_log(name: str, content: str) -> Path:
    ensure_state_dirs()
    path = LOGS_DIR / name
    path.write_text(content, encoding="utf-8")
    return path


def normalize_output(value: str) -> str:
    return value.replace("\r\n", "\n").replace("\r", "\n")


def parse_marked_json(output: str) -> dict:
    text = normalize_output(output)
    match = re.search(re.escape(RESULT_BEGIN) + r"\s*(.*?)\s*" + re.escape(RESULT_END), text, re.DOTALL)
    if not match:
        raise LabError(f"lab result markers are missing; output was:\n{text[-4000:]}")
    body = match.group(1).strip().lstrip("\ufeff")
    start = body.find("{")
    end = body.rfind("}")
    if start < 0 or end < start:
        raise LabError(f"lab result does not contain a JSON object:\n{body[-4000:]}")
    try:
        return json.loads(body[start : end + 1])
    except json.JSONDecodeError as exc:
        raise LabError(f"lab result JSON is invalid: {exc}\n{body[-4000:]}") from exc


def write_json(path: Path, value: object) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def read_json(path: Path) -> dict:
    return json.loads(path.read_text(encoding="utf-8"))


class RemoteLab:
    def __init__(self, config: LabConfig):
        self.config = config
        self.env = None
        self.temp_dir = None

    def __enter__(self):
        ensure_state_dirs()
        self.temp_dir = tempfile.TemporaryDirectory(prefix="noone-winlab-")
        askpass = Path(self.temp_dir.name) / "askpass.sh"
        askpass.write_text(
            "#!/bin/sh\nprintf '%s\\n' \"$NOONE_WINDOWS_LAB_SSH_PASSWORD\"\n",
            encoding="utf-8",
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

    def _ssh_options(self) -> list[str]:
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
        ]

    def _ssh_command(
        self,
        host: str,
        remote_command: str,
        *,
        extra_ssh_args: list[str] | None = None,
    ) -> list[str]:
        return [
            *self._ssh_options(),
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
        try:
            if input_text is None:
                proc = subprocess.run(
                    command,
                    stdin=subprocess.DEVNULL,
                    capture_output=True,
                    text=True,
                    errors="replace",
                    env=self.env,
                    cwd=str(REPO_ROOT),
                    timeout=timeout,
                )
            else:
                proc = subprocess.run(
                    command,
                    input=input_text,
                    capture_output=True,
                    text=True,
                    errors="replace",
                    env=self.env,
                    cwd=str(REPO_ROOT),
                    timeout=timeout,
                )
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
                            f"127.0.0.1:{remote_port}:127.0.0.1:{server.server_port}",
                        ],
                        timeout=timeout,
                    )
                    break
                except LabError as exc:
                    if attempt < 3 and "remote port forwarding failed" in str(exc).lower():
                        continue
                    raise
        finally:
            server.shutdown()
            server.server_close()

        hashes = []
        for line in normalize_output(stdout).splitlines():
            if line.startswith(UPLOAD_HASH_PREFIX):
                hashes.append(line[len(UPLOAD_HASH_PREFIX):].strip().lower())
        if not hashes or hashes[-1] != expected_hash:
            received = hashes[-1] if hashes else "missing"
            raise LabError(
                f"upload checksum mismatch for {host}:{destination}; expected {expected_hash}, received {received}"
            )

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


def validate_windows_executable(path: Path) -> None:
    if not path.is_file():
        raise LabError(f"Windows executable does not exist: {path}")
    if path.stat().st_size < 10_000_000:
        raise LabError(f"Windows executable is smaller than expected: {path}")
    with path.open("rb") as handle:
        if handle.read(2) != b"MZ":
            raise LabError(f"Windows executable has an invalid header: {path}")


def ensure_hosting_bundle_local(override: str | None) -> Path:
    if override:
        path = Path(override).expanduser().resolve()
        validate_windows_executable(path)
        return path
    if LOCAL_HOSTING_BUNDLE.is_file():
        try:
            validate_windows_executable(LOCAL_HOSTING_BUNDLE)
            return LOCAL_HOSTING_BUNDLE
        except LabError:
            LOCAL_HOSTING_BUNDLE.unlink(missing_ok=True)

    LOCAL_UPLOADS_DIR.mkdir(parents=True, exist_ok=True)
    temporary = LOCAL_HOSTING_BUNDLE.with_suffix(LOCAL_HOSTING_BUNDLE.suffix + ".part")
    request = urllib.request.Request(HOSTING_BUNDLE_URL, headers={"User-Agent": "NoOneWindowsLab/1.0"})
    try:
        with urllib.request.urlopen(request, timeout=60) as response, temporary.open("wb") as output:
            while True:
                chunk = response.read(1024 * 1024)
                if not chunk:
                    break
                output.write(chunk)
        validate_windows_executable(temporary)
        os.replace(temporary, LOCAL_HOSTING_BUNDLE)
    except Exception as exc:
        temporary.unlink(missing_ok=True)
        raise LabError(f"download hosting bundle: {exc}") from exc
    return LOCAL_HOSTING_BUNDLE


def host_has_aspnet_core_8(lab: RemoteLab, host: str) -> bool:
    script = r"""
$marker='NOONE_LAB_ASPNET8=no'
$dotnet=Join-Path $env:ProgramFiles 'dotnet\dotnet.exe'
if (Test-Path -LiteralPath $dotnet) {
    $runtimes=@(& $dotnet --list-runtimes 2>$null)
    if (@($runtimes | Where-Object { $_ -match '^Microsoft\.AspNetCore\.App 8\.' }).Count -gt 0) {
        $marker='NOONE_LAB_ASPNET8=yes'
    }
}
Write-Output $marker
"""
    stdout, _ = lab.run_powershell(host, script, timeout=60)
    return "NOONE_LAB_ASPNET8=yes" in normalize_output(stdout).splitlines()


def provision_one(lab: RemoteLab, host: str, bundle_path: Path | None, skip_hosting_bundle: bool) -> dict:
    try:
        upload_scripts(lab, host, ["provision.ps1"])
        arguments = ["-InstallNetFx3"]
        if not skip_hosting_bundle and not host_has_aspnet_core_8(lab, host):
            if bundle_path is None:
                raise LabError("local hosting bundle is unavailable")
            print(f"[provision] {host}: uploading ASP.NET Core Hosting Bundle {HOSTING_BUNDLE_VERSION}")
            lab.upload_file(host, REMOTE_HOSTING_BUNDLE, bundle_path, timeout=900)
            arguments.extend(["-HostingBundlePath", ps_quote(REMOTE_HOSTING_BUNDLE)])
        utc_now = datetime.datetime.now(datetime.timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")
        arguments.extend(["-UtcNow", ps_quote(utc_now)])
        stdout, stderr = lab.run_ps1(host, "provision.ps1", arguments, timeout=1800)
        log_path = write_log(f"{host}-provision.log", stdout + ("\n[stderr]\n" + stderr if stderr else ""))
        result = parse_marked_json(stdout)
        ok = bool(result.get("ok")) and not result.get("fatal_errors")
        return {"host": host, "ok": ok, "result": result, "log": str(log_path)}
    except Exception as exc:
        log_path = write_log(f"{host}-provision-error.log", str(exc) + "\n")
        return {"host": host, "ok": False, "error": str(exc), "log": str(log_path)}


def cmd_provision(args) -> int:
    config = load_config()
    hosts = tuple(args.host) if args.host else config.hosts
    unknown = [host for host in hosts if host not in config.hosts]
    if unknown:
        raise LabError("requested host is not present in lab configuration: " + ", ".join(unknown))

    bundle_path = None
    if not args.skip_hosting_bundle:
        bundle_path = ensure_hosting_bundle_local(args.bundle)
        print(f"[provision] hosting bundle: {bundle_path}")

    print(f"[provision] starting {len(hosts)} host(s)")
    with RemoteLab(config) as lab:
        with concurrent.futures.ThreadPoolExecutor(max_workers=min(4, len(hosts))) as pool:
            futures = {
                pool.submit(provision_one, lab, host, bundle_path, args.skip_hosting_bundle): host
                for host in hosts
            }
            results = []
            for future in concurrent.futures.as_completed(futures):
                entry = future.result()
                results.append(entry)
                if entry.get("ok"):
                    result = entry.get("result", {})
                    print(
                        f"[provision] {entry['host']}: ok "
                        f"os_build={result.get('os_build')} "
                        f"iis={result.get('iis_version')} "
                        f"netfx3={result.get('netfx3_state')} "
                        f"netfx4={result.get('netfx4_version')} "
                        f"ancm_v2={result.get('ancm_v2_installed')}"
                    )
                else:
                    print(f"[provision] {entry['host']}: failed: {entry.get('error', 'see result')}")

    results.sort(key=lambda item: item["host"])
    write_json(PROVISION_REPORT_PATH, {"hosts": results})
    failed = [entry for entry in results if not entry.get("ok")]
    print(f"[provision] report: {PROVISION_REPORT_PATH}")
    return 1 if failed else 0


def build_host_payload() -> None:
    if HOST_PUBLISH_DIR.exists():
        shutil.rmtree(HOST_PUBLISH_DIR)
    HOST_PUBLISH_DIR.mkdir(parents=True, exist_ok=True)
    env = os.environ.copy()
    env["DOTNET_CLI_TELEMETRY_OPTOUT"] = "1"
    env["DOTNET_NOLOGO"] = "1"
    env["MSBUILDDISABLENODEREUSE"] = "1"
    command = [
        "dotnet",
        "publish",
        str(HOST_PROJECT),
        "-c",
        "Release",
        "-r",
        "win-x64",
        "--self-contained",
        "false",
        "-p:UseAppHost=false",
        "-o",
        str(HOST_PUBLISH_DIR),
        "--nologo",
    ]
    proc = subprocess.run(command, capture_output=True, text=True, env=env, cwd=str(REPO_ROOT))
    output = normalize_output((proc.stdout or "") + "\n" + (proc.stderr or ""))
    write_log("host-publish.log", output)
    if proc.returncode != 0:
        raise LabError(f"dotnet publish failed with exit code {proc.returncode}:\n{output[-6000:]}")

    required = [
        "NoOneIISPrivHost.dll",
        "NoOneIISPrivHost.deps.json",
        "NoOneIISPrivHost.runtimeconfig.json",
        "web.config",
    ]
    missing = [name for name in required if not (HOST_PUBLISH_DIR / name).is_file()]
    if missing:
        raise LabError("published IIS host is missing required files: " + ", ".join(missing))

    with zipfile.ZipFile(HOST_ZIP, "w", compression=zipfile.ZIP_DEFLATED) as archive:
        for path in sorted(HOST_PUBLISH_DIR.rglob("*")):
            if path.is_file():
                archive.write(path, path.relative_to(HOST_PUBLISH_DIR).as_posix())


def feature_state(host_result: dict, name: str) -> str:
    features = host_result.get("iis_features") or {}
    return str(features.get(name, "Unavailable"))


def dotnet_has_aspnet_core_8(host_result: dict) -> bool:
    for runtime in host_result.get("dotnet_runtimes") or []:
        if str(runtime).startswith("Microsoft.AspNetCore.App 8."):
            return True
    return False


def site_specs(host_result: dict) -> tuple[list[dict], list[dict]]:
    specs: list[dict] = []
    unavailable: list[dict] = []

    if feature_state(host_result, "Web-Asp-Net45") == "Installed":
        specs.append(
            {
                "name": "iis-ashx-v4",
                "port": 8081,
                "profile": "iis-ashx",
                "runtime": "dotnet",
                "managed_runtime_version": "v4.0",
                "managed_runtime_requested": "v4.0",
                "hosting_model": "",
                "business_path": "/business.txt",
                "host_source": "",
            }
        )
    else:
        unavailable.append({"name": "iis-ashx-v4", "reason": "Web-Asp-Net45 is not installed"})

    if (
        str(host_result.get("netfx3_state", "")).lower() == "enabled"
        and feature_state(host_result, "Web-Asp-Net") == "Installed"
        and feature_state(host_result, "Web-Net-Ext") == "Installed"
    ):
        specs.append(
            {
                "name": "iis-ashx-v2",
                "port": 8082,
                "profile": "iis-ashx",
                "runtime": "dotnet",
                "managed_runtime_version": "v2.0",
                "managed_runtime_requested": "v2.0",
                "hosting_model": "",
                "business_path": "/business.txt",
                "host_source": "",
            }
        )
    else:
        unavailable.append(
            {
                "name": "iis-ashx-v2",
                "reason": "NetFx3 or IIS ASP.NET 3.5 features are unavailable",
            }
        )

    if host_result.get("ancm_v2_installed") and dotnet_has_aspnet_core_8(host_result):
        for name, port, model in (
            ("aspnet-core-inprocess", 8083, "InProcess"),
            ("aspnet-core-outofprocess", 8084, "OutOfProcess"),
        ):
            specs.append(
                {
                    "name": name,
                    "port": port,
                    "profile": "aspnet-core",
                    "runtime": "dotnet",
                    "managed_runtime_version": "none",
                    "managed_runtime_requested": "No Managed Code",
                    "hosting_model": model,
                    "business_path": "/business",
                    "host_source": REMOTE_HOST_DIR,
                }
            )
    else:
        reason = "ASP.NET Core 8 runtime or AspNetCoreModuleV2 is unavailable"
        unavailable.append({"name": "aspnet-core-inprocess", "reason": reason})
        unavailable.append({"name": "aspnet-core-outofprocess", "reason": reason})
    return specs, unavailable


def direct_http_get(url: str, timeout: float = 5.0) -> tuple[int, str]:
    curl_path = shutil.which("curl")
    if curl_path:
        command = [
            curl_path,
            "--noproxy",
            "*",
            "--silent",
            "--show-error",
            "--connect-timeout",
            str(timeout),
            "--max-time",
            str(timeout),
            "--write-out",
            "\n%{http_code}",
            url,
        ]
        proc = subprocess.run(
            command,
            capture_output=True,
            text=True,
            errors="replace",
            timeout=timeout + 5,
        )
        if proc.returncode != 0:
            raise LabError(f"curl failed for {url}: {proc.stderr.strip()}")
        body, separator, status_text = proc.stdout.rpartition("\n")
        if not separator or not status_text.strip().isdigit():
            raise LabError(f"curl returned an invalid response for {url}")
        return int(status_text.strip()), body

    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(url, timeout=timeout) as response:
        body = response.read().decode("utf-8", errors="replace")
        return int(response.status), body


def wait_business_ready(url: str, timeout: float = 45.0) -> str:
    deadline = time.monotonic() + timeout
    last_error = ""
    while time.monotonic() < deadline:
        try:
            status, body = direct_http_get(url)
            if status == 200 and "business_ok" in body:
                return body
            last_error = f"status={status} body={body[:500]}"
        except Exception as exc:
            last_error = str(exc)
        time.sleep(1)
    raise LabError(f"business endpoint {url} did not become ready: {last_error}")


def prepare_one_host(lab: RemoteLab, entry: dict, host_zip_ready: bool) -> dict:
    host = entry["host"]
    if not entry.get("ok"):
        return {
            "host": host,
            "ok": False,
            "error": entry.get("error", "provision failed"),
            "sites": [],
            "unavailable": [],
        }

    host_result = entry.get("result") or {}
    specs, unavailable = site_specs(host_result)
    outcome = {
        "host": host,
        "ok": True,
        "host_info": host_result,
        "sites": [],
        "unavailable": unavailable,
        "errors": [],
    }
    if not specs:
        return outcome

    try:
        upload_scripts(lab, host, ["create-site.ps1", "control-site.ps1", "deploy-host.ps1"])
        if any(spec["profile"] == "aspnet-core" for spec in specs):
            if not host_zip_ready:
                raise LabError("ASP.NET Core host package was not built")
            remote_zip = remote_path("uploads", "host-win-x64.zip")
            lab.upload_bytes(host, remote_zip, HOST_ZIP.read_bytes(), timeout=300)
            stdout, stderr = lab.run_ps1(
                host,
                "deploy-host.ps1",
                ["-Archive", ps_quote(remote_zip)],
                timeout=300,
            )
            write_log(f"{host}-deploy-host.log", stdout + ("\n[stderr]\n" + stderr if stderr else ""))
            deploy_result = parse_marked_json(stdout)
            if not deploy_result.get("ok"):
                raise LabError(f"deploy-host.ps1 reported failure: {deploy_result}")
    except Exception as exc:
        outcome["ok"] = False
        outcome["errors"].append(str(exc))
        return outcome

    for spec in specs:
        arguments = [
            "-Name",
            ps_quote(spec["name"]),
            "-Port",
            str(spec["port"]),
            "-ManagedRuntimeVersion",
            ps_quote(spec["managed_runtime_version"]),
        ]
        if spec["hosting_model"]:
            arguments.extend(["-HostingModel", ps_quote(spec["hosting_model"])])
        if spec["host_source"]:
            arguments.extend(["-HostSource", ps_quote(spec["host_source"])])

        site_entry = {
            "id": f"{host.replace('.', '-')}-{spec['port']}-{spec['name']}",
            "name": spec["name"],
            "host": host,
            "hostname": host_result.get("hostname", ""),
            "os_caption": host_result.get("os_caption", ""),
            "os_build": int(host_result.get("os_build") or 0),
            "profile": spec["profile"],
            "runtime": spec["runtime"],
            "managed_runtime_version": spec["managed_runtime_version"],
            "managed_runtime_requested": spec["managed_runtime_requested"],
            "hosting_model": spec["hosting_model"],
            "port": spec["port"],
            "business_url": f"http://{host}:{spec['port']}{spec['business_path']}",
            "endpoint": (
                f"http://{host}:{spec['port']}/noone.ashx"
                if spec["profile"] == "iis-ashx"
                else f"http://{host}:{spec['port']}{spec['business_path']}"
            ),
            "ready": False,
        }
        try:
            stdout, stderr = lab.run_ps1(host, "create-site.ps1", arguments, timeout=300)
            write_log(
                f"{host}-create-{spec['name']}.log",
                stdout + ("\n[stderr]\n" + stderr if stderr else ""),
            )
            create_result = parse_marked_json(stdout)
            if not create_result.get("ok"):
                raise LabError(f"create-site.ps1 reported failure: {create_result}")
            site_entry["managed_runtime_version"] = create_result.get("managed_runtime_version", "")
            site_entry["app_pool"] = create_result.get("app_pool", "")
            site_entry["physical_path"] = create_result.get("physical_path", "")
            wait_business_ready(site_entry["business_url"])
            site_entry["ready"] = True
        except Exception as exc:
            site_entry["error"] = str(exc)
            outcome["errors"].append(f"{spec['name']}: {exc}")
        outcome["sites"].append(site_entry)

    return outcome


def cmd_prepare(args) -> int:
    provision_report_path = Path(args.provision_report).expanduser() if args.provision_report else PROVISION_REPORT_PATH
    if not provision_report_path.is_file():
        raise LabError(f"provision report does not exist: {provision_report_path}; run provision first")
    report = read_json(provision_report_path)
    entries = report.get("hosts") or []
    if not entries:
        raise LabError(f"provision report contains no hosts: {provision_report_path}")

    print("[prepare] publishing ASP.NET Core IIS host")
    build_host_payload()
    print(f"[prepare] host package: {HOST_ZIP}")

    config = load_config()
    hosts = set(config.hosts)
    selected_entries = [entry for entry in entries if entry.get("host") in hosts]
    if args.host:
        selected = set(args.host)
        selected_entries = [entry for entry in selected_entries if entry.get("host") in selected]
        missing = [host for host in args.host if host not in config.hosts]
        if missing:
            raise LabError("requested host is not present in lab configuration: " + ", ".join(missing))
    if not selected_entries:
        raise LabError("no provisioned hosts matched the prepare request")

    outcomes = []
    with RemoteLab(config) as lab:
        with concurrent.futures.ThreadPoolExecutor(max_workers=min(4, len(selected_entries))) as pool:
            futures = [pool.submit(prepare_one_host, lab, entry, True) for entry in selected_entries]
            for future in concurrent.futures.as_completed(futures):
                outcome = future.result()
                outcomes.append(outcome)
                ready = [site for site in outcome.get("sites", []) if site.get("ready")]
                failed = [site for site in outcome.get("sites", []) if not site.get("ready")]
                print(
                    f"[prepare] {outcome['host']}: ready={len(ready)} "
                    f"failed={len(failed)} unavailable={len(outcome.get('unavailable', []))}"
                )
                for site in ready:
                    print(f"[prepare]   {site['id']} {site['business_url']}")
                for site in failed:
                    print(f"[prepare]   failed {site['id']}: {site.get('error', 'unknown')}")

    outcomes.sort(key=lambda item: item["host"])
    manifest_hosts = []
    all_sites = []
    for outcome in outcomes:
        host_info = outcome.get("host_info") or {}
        ready_sites = [site for site in outcome.get("sites", []) if site.get("ready")]
        all_sites.extend(ready_sites)
        manifest_hosts.append(
            {
                "host": outcome["host"],
                "hostname": host_info.get("hostname", ""),
                "os_caption": host_info.get("os_caption", ""),
                "os_build": int(host_info.get("os_build") or 0),
                "iis_version": host_info.get("iis_version"),
                "powershell_version": host_info.get("powershell_version"),
                "netfx3_state": host_info.get("netfx3_state"),
                "netfx4_version": host_info.get("netfx4_version"),
                "netfx4_release": host_info.get("netfx4_release"),
                "dotnet_runtimes": host_info.get("dotnet_runtimes") or [],
                "sites": ready_sites,
            }
        )

    manifest = {
        "version": 1,
        "generated_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "hosts": manifest_hosts,
        "sites": all_sites,
    }
    write_json(MANIFEST_PATH, manifest)
    write_json(PREPARE_REPORT_PATH, {"hosts": outcomes, "manifest": str(MANIFEST_PATH)})
    print(f"[prepare] manifest: {MANIFEST_PATH}")
    print(f"[prepare] report: {PREPARE_REPORT_PATH}")

    if not all_sites:
        print("[prepare] no ready IIS sites were created", file=sys.stderr)
        return 1
    failed_hosts = [outcome for outcome in outcomes if not outcome.get("ok") or outcome.get("errors")]
    return 1 if failed_hosts else 0


def find_site(manifest: dict, target_id: str) -> dict:
    for site in manifest.get("sites") or []:
        if site.get("id") == target_id:
            return site
    raise LabError(f"target not found in manifest: {target_id}")


def cmd_deploy(args) -> int:
    manifest = read_json(MANIFEST_PATH)
    site = find_site(manifest, args.target)
    source = Path(args.file).expanduser().resolve()
    if not source.is_file():
        raise LabError(f"deploy source does not exist: {source}")

    safe_name = re.sub(r"[^A-Za-z0-9._-]", "_", source.name)
    if not safe_name:
        raise LabError("deploy source has no usable filename")
    remote_source = remote_path("uploads", uuid.uuid4().hex, safe_name)
    action = "deploy-ashx" if site["profile"] == "iis-ashx" else "deploy-middleware"

    config = load_config()
    with RemoteLab(config) as lab:
        upload_scripts(lab, site["host"], ["control-site.ps1"])
        lab.upload_bytes(site["host"], remote_source, source.read_bytes(), timeout=300)
        stdout, stderr = lab.run_ps1(
            site["host"],
            "control-site.ps1",
            [
                "-Name",
                ps_quote(site["name"]),
                "-Action",
                ps_quote(action),
                "-Source",
                ps_quote(remote_source),
            ],
            timeout=300,
        )
        write_log(
            f"{site['host']}-deploy-{site['name']}.log",
            stdout + ("\n[stderr]\n" + stderr if stderr else ""),
        )
        result = parse_marked_json(stdout)
        if not result.get("ok"):
            raise LabError(f"site deployment failed: {result}")
        wait_business_ready(site["business_url"], timeout=30)
    print(json.dumps(result, ensure_ascii=False, indent=2))
    return 0


def cmd_control(args) -> int:
    manifest = read_json(MANIFEST_PATH)
    site = None
    if args.target:
        site = find_site(manifest, args.target)
        host = site["host"]
        site_name = site["name"]
    else:
        host = args.host
        site_name = ""
    if not host:
        raise LabError("control requires --target or --host")
    if args.action in ("recycle", "start", "stop") and not site:
        raise LabError(f"action {args.action} requires --target")

    config = load_config()
    if host not in config.hosts:
        raise LabError(f"host is not present in lab configuration: {host}")
    arguments = ["-Action", ps_quote(args.action)]
    if site_name:
        arguments.extend(["-Name", ps_quote(site_name)])
    if args.since:
        arguments.extend(["-Since", ps_quote(args.since)])

    with RemoteLab(config) as lab:
        upload_scripts(lab, host, ["control-site.ps1"])
        stdout, stderr = lab.run_ps1(host, "control-site.ps1", arguments, timeout=120)
        write_log(
            f"{host}-control-{args.action}.log",
            stdout + ("\n[stderr]\n" + stderr if stderr else ""),
        )
        result = parse_marked_json(stdout)
        if not result.get("ok"):
            raise LabError(f"site control failed: {result}")
    print(json.dumps(result, ensure_ascii=False, indent=2))
    return 0


def cmd_run(args) -> int:
    if not MANIFEST_PATH.is_file():
        raise LabError(f"manifest does not exist: {MANIFEST_PATH}; run prepare first")
    manifest = read_json(MANIFEST_PATH)
    if not manifest.get("sites"):
        raise LabError(f"manifest contains no ready sites: {MANIFEST_PATH}")
    selected_manifest = filter_manifest_sites(manifest, args.site or [])
    results_path = Path(args.results) if args.results else default_results_path(bool(args.site))
    if not results_path.is_absolute():
        results_path = REPO_ROOT / results_path
    use_tunnel = not args.no_tunnel

    env = os.environ.copy()
    env["NOONE_WINDOWS_LAB_MANIFEST"] = str(MANIFEST_PATH)
    env["NOONE_WINDOWS_LAB_RESULTS"] = str(results_path)
    if args.site:
        env["NOONE_WINDOWS_LAB_REQUIRE_FULL_MATRIX"] = "0"
    command = [
        "go",
        "test",
        "-v",
        "-count=1",
        "-timeout",
        args.timeout,
        "-run",
        args.run,
        *args.extra,
        "./tests/integration",
    ]
    with tempfile.TemporaryDirectory(prefix="noone-winlab-run-") as temp_dir:
        if args.site and not use_tunnel:
            manifest_path = Path(temp_dir) / "manifest.json"
            write_json(manifest_path, selected_manifest)
            env["NOONE_WINDOWS_LAB_MANIFEST"] = str(manifest_path)
            proc = subprocess.run(command, env=env, cwd=str(REPO_ROOT))
            return proc.returncode
        if not use_tunnel:
            proc = subprocess.run(command, env=env, cwd=str(REPO_ROOT))
            return proc.returncode

        print("[run] direct site probe unavailable; using SSH loopback tunnels")
        config = load_config()
        with RemoteLab(config) as lab:
            tunneled, processes = start_site_tunnels(lab, selected_manifest)
            try:
                manifest_path = Path(temp_dir) / "manifest.json"
                write_json(manifest_path, tunneled)
                env["NOONE_WINDOWS_LAB_MANIFEST"] = str(manifest_path)
                proc = subprocess.run(command, env=env, cwd=str(REPO_ROOT))
                return proc.returncode
            finally:
                for process in processes:
                    stop_process(process)


def filter_manifest_sites(manifest: dict, site_ids: list[str]) -> dict:
    if not site_ids:
        return manifest
    wanted = set(site_ids)
    available = {str(site.get("id") or "") for site in manifest.get("sites") or []}
    missing = sorted(wanted - available)
    if missing:
        raise LabError("unknown manifest site IDs: " + ", ".join(missing))
    filtered = json.loads(json.dumps(manifest))
    filtered["sites"] = [site for site in filtered.get("sites") or [] if str(site.get("id") or "") in wanted]
    selected_hosts = {str(site.get("host") or "") for site in filtered["sites"]}
    filtered["hosts"] = [host for host in filtered.get("hosts") or [] if str(host.get("host") or "") in selected_hosts]
    return filtered


def default_results_path(targeted: bool) -> Path:
    if targeted:
        return STATE_DIR / "privilege-targeted-results.json"
    return STATE_DIR / "privilege-results.json"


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


def tunneled_manifest(manifest: dict, local_ports: dict[str, int]) -> dict:
    updated = json.loads(json.dumps(manifest))
    for site in updated.get("sites") or []:
        local_port = local_ports[site["id"]]
        for key in ("endpoint", "business_url"):
            parts = urllib.parse.urlsplit(site[key])
            if parts.scheme not in ("http", "https"):
                continue
            site[key] = urllib.parse.urlunsplit(
                (parts.scheme, f"127.0.0.1:{local_port}", parts.path, parts.query, parts.fragment)
            )
    return updated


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
            *lab._ssh_options(),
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


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Windows IIS privilege lab orchestrator")
    subparsers = parser.add_subparsers(dest="command", required=True)

    provision = subparsers.add_parser("provision", help="install IIS, NetFx3, and ASP.NET Core Hosting Bundle")
    provision.add_argument("--host", action="append", help="limit provisioning to a configured host")
    provision.add_argument("--bundle", help="use a local ASP.NET Core Hosting Bundle executable")
    provision.add_argument("--skip-hosting-bundle", action="store_true", help="skip ASP.NET Core Hosting Bundle installation")
    provision.set_defaults(func=cmd_provision)

    prepare = subparsers.add_parser("prepare", help="publish host and create IIS sites")
    prepare.add_argument("--provision-report")
    prepare.add_argument("--host", action="append", help="limit site preparation to a configured host")
    prepare.set_defaults(func=cmd_prepare)

    deploy = subparsers.add_parser("deploy", help="deploy generated handler or middleware to a lab site")
    deploy.add_argument("--target", required=True)
    deploy.add_argument("--file", required=True)
    deploy.set_defaults(func=cmd_deploy)

    control = subparsers.add_parser("control", help="control a lab site, service, or query crash events")
    control.add_argument("--target")
    control.add_argument("--host")
    control.add_argument("--since", help="UTC RFC3339 start time for crash-events")
    control.add_argument(
        "--action",
        required=True,
        choices=[
            "status",
            "recycle",
            "start",
            "stop",
            "stop-spooler",
            "start-spooler",
            "spooler-status",
            "appx-status",
            "stop-appx",
            "start-appx",
            "crash-events",
        ],
    )
    control.set_defaults(func=cmd_control)

    run = subparsers.add_parser("run", help="run the Go Windows IIS privilege integration test")
    run.add_argument("--timeout", default="45m")
    run.add_argument("--run", default="^TestWindowsIISPrivilegeIntegration$")
    run.add_argument("--site", action="append", help="limit execution to a manifest site ID")
    run.add_argument("--results", help="write the privilege report to this path")
    run.add_argument("--no-tunnel", action="store_true", help="disable automatic SSH loopback tunnels")
    run.add_argument("extra", nargs=argparse.REMAINDER, help="additional arguments passed before the package")
    run.set_defaults(func=cmd_run)
    return parser


def main() -> int:
    parser = build_parser()
    args = parser.parse_args()
    try:
        return int(args.func(args) or 0)
    except LabError as exc:
        print(f"[windows-lab] {exc}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("[windows-lab] interrupted", file=sys.stderr)
        return 130


if __name__ == "__main__":
    raise SystemExit(main())
