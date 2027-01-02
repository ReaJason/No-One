#!/usr/bin/env python3
"""Loopback QA deployment and reset service for the NoOne Tier 0 lab."""

from __future__ import annotations

import argparse
import base64
import contextlib
import dataclasses
import hashlib
import http.server
import ipaddress
import json
import os
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any, Callable

REPO_ROOT = Path(__file__).resolve().parents[2]
SCRIPTS_DIR = REPO_ROOT / "tests" / "scripts"
WINDOWS_LAB_DIR = SCRIPTS_DIR / "windows-lab"
if str(SCRIPTS_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR))

import with_lab_lock  # noqa: E402

_SAFE_FILENAME_RE = re.compile(r"^[A-Za-z0-9._-]+$")
_MAX_BODY_BYTES = 16 * 1024 * 1024
_DEFAULT_HOST = "127.0.0.1"
_DEFAULT_PORT = 28080


class DeployerError(RuntimeError):
    def __init__(self, message: str, status_code: int = 400) -> None:
        super().__init__(message)
        self.status_code = status_code


@dataclasses.dataclass(frozen=True)
class LinuxTargetSpec:
    target_id: str
    runtime: str
    tier: str
    deploy_rel_dir: str
    accepted_extensions: tuple[str, ...]
    default_filename: str
    business_url: str
    endpoint_templates: dict[str, str]
    probe_host: str | None = "127.0.0.1"
    probe_port: int | None = None
    reload_url: str | None = None
    define_class_url: str | None = None
    sandbox_dir: str = "/sandbox"
    readonly_dir: str = "/sandbox/readonly_dir"
    sqlite_db_path: str = "/sandbox/noonelab.sqlite3"
    network: str = "net_dmz"
    host_reachable: bool = True
    notes: str = ""


@dataclasses.dataclass(frozen=True)
class DeployerConfig:
    repo_root: Path = REPO_ROOT
    public_host: str = _DEFAULT_HOST
    runtime_dir: Path | None = None
    compose_file: Path | None = None
    windows_state_dir: Path | None = None
    dotnet_compiler: Callable[[Path, Path, Path], Path] | None = None
    probe_timeout: float = 1.5

    @property
    def resolved_runtime_dir(self) -> Path:
        return self.runtime_dir if self.runtime_dir is not None else self.repo_root / "tests" / "lab" / "runtime"

    @property
    def resolved_compose_file(self) -> Path:
        return self.compose_file if self.compose_file is not None else self.repo_root / "tests" / "lab" / "compose.yaml"

    @property
    def resolved_windows_state_dir(self) -> Path:
        return self.windows_state_dir if self.windows_state_dir is not None else self.repo_root / "build" / "windows-lab"


LINUX_TARGETS: dict[str, LinuxTargetSpec] = {
    "linux-php-fpm": LinuxTargetSpec(
        target_id="linux-php-fpm",
        runtime="php",
        tier="core",
        deploy_rel_dir="php/web",
        accepted_extensions=(".php",),
        default_filename="noone.php",
        business_url="http://127.0.0.1:28081/",
        endpoint_templates={
            "http": "http://127.0.0.1:28081/{filename}",
            "strict_gateway": "http://127.0.0.1:28092/php/{filename}",
        },
        probe_port=28081,
        notes="PHP 8.4 FPM with mysqli, pdo_mysql, pgsql, pdo_pgsql, sqlite3, pdo_sqlite",
    ),
    "linux-tomcat10-jdk17": LinuxTargetSpec(
        target_id="linux-tomcat10-jdk17",
        runtime="java",
        tier="core",
        deploy_rel_dir="java/web",
        accepted_extensions=(".jsp", ".jspx", ".b64class", ".class"),
        default_filename="noone.jsp",
        business_url="http://127.0.0.1:28082/index.jsp",
        endpoint_templates={
            "http": "http://127.0.0.1:28082/{filename}",
            "https_ca": "https://127.0.0.1:28442/{filename}",
            "https_selfsigned": "https://127.0.0.1:28443/{filename}",
            "https_mtls": "https://127.0.0.1:28446/{filename}",
            "direct": "http://127.0.0.1:38082/{filename}",
            "strict_gateway": "http://127.0.0.1:28092/{filename}",
        },
        probe_port=28082,
        define_class_url="http://127.0.0.1:28082/base64_define_class.jsp",
        notes="Tomcat 10.1 (JDK 17, jakarta.*); external JDBC JARs staged in /opt/noone-drivers",
    ),
    "linux-tomcat85-jdk8": LinuxTargetSpec(
        target_id="linux-tomcat85-jdk8",
        runtime="java",
        tier="tier0",
        deploy_rel_dir="java8/web",
        accepted_extensions=(".jsp", ".jspx", ".b64class", ".class"),
        default_filename="noone.jsp",
        business_url="http://127.0.0.1:28083/index.jsp",
        endpoint_templates={
            "http": "http://127.0.0.1:28083/{filename}",
            "https_ca": "https://127.0.0.1:28444/{filename}",
            "direct": "http://127.0.0.1:38083/{filename}",
        },
        probe_port=28083,
        define_class_url="http://127.0.0.1:28083/base64_define_class.jsp",
        notes="Tomcat 8.5 (JDK 8, javax.*); PostgreSQL/MySQL/SQLite JDBC JARs and JNDI DataSources preloaded",
    ),
    "linux-node22-cjs": LinuxTargetSpec(
        target_id="linux-node22-cjs",
        runtime="nodejs",
        tier="core",
        deploy_rel_dir="node/deploy",
        accepted_extensions=(".js", ".cjs"),
        default_filename="noone-middleware.js",
        business_url="http://127.0.0.1:28084/",
        endpoint_templates={
            "http": "http://127.0.0.1:28084/",
            "ws": "ws://127.0.0.1:28084/",
            "buffered_no_ws": "http://127.0.0.1:28090/",
        },
        probe_port=28084,
        notes="Node.js 22 CommonJS hot-reloading host with WebSocket Upgrade support and DB CLI tools",
    ),
    "linux-node22-esm": LinuxTargetSpec(
        target_id="linux-node22-esm",
        runtime="nodejs",
        tier="tier0",
        deploy_rel_dir="node-esm/deploy",
        accepted_extensions=(".mjs", ".js"),
        default_filename="noone-middleware.mjs",
        business_url="http://127.0.0.1:28086/",
        endpoint_templates={
            "http": "http://127.0.0.1:28086/",
            "ws": "ws://127.0.0.1:28086/",
            "direct": "http://127.0.0.1:38086/",
        },
        probe_port=28086,
        reload_url="http://127.0.0.1:28086/__lab_reload",
        notes="Node.js 22 ES Module hot-reloading host with WebSocket Upgrade support and DB CLI tools",
    ),
    "linux-aspnet8": LinuxTargetSpec(
        target_id="linux-aspnet8",
        runtime="dotnet",
        tier="core",
        deploy_rel_dir="dotnet/deploy",
        accepted_extensions=(".cs", ".dll"),
        default_filename="NoOneMiddleware.cs",
        business_url="http://127.0.0.1:28085/",
        endpoint_templates={
            "http": "http://127.0.0.1:28085/",
            "https_ca": "https://127.0.0.1:28445/",
            "mvc_action": "http://127.0.0.1:28085/mvc/hello",
            "ws": "ws://127.0.0.1:28085/",
            "wss_ca": "wss://127.0.0.1:28445/",
        },
        probe_port=28085,
        notes="ASP.NET Core 8 Kestrel host with WebSockets, /mvc/hello controller, and appsettings.json ConnectionStrings",
    ),
    "linux-audit": LinuxTargetSpec(
        target_id="linux-audit",
        runtime="java",
        tier="tier0",
        deploy_rel_dir="linux-audit/web",
        accepted_extensions=(".jsp", ".jspx", ".b64class", ".class"),
        default_filename="noone.jsp",
        business_url="http://127.0.0.1:28087/index.jsp",
        endpoint_templates={
            "http": "http://127.0.0.1:28087/{filename}",
        },
        probe_port=28087,
        define_class_url="http://127.0.0.1:28087/base64_define_class.jsp",
        notes="Isolated non-root Tomcat 10 container with sudoers rule, file capability sample, and mock local K8s API",
    ),
    "internal-pivot-php": LinuxTargetSpec(
        target_id="internal-pivot-php",
        runtime="php",
        tier="tier0",
        deploy_rel_dir="internal-php/web",
        accepted_extensions=(".php",),
        default_filename="noone.php",
        business_url="http://internal-target.lab:8080/",
        endpoint_templates={
            "internal_http": "http://internal-target.lab:8080/{filename}",
            "internal_alias_http": "http://internal-web.lab:8080/{filename}",
        },
        probe_host=None,
        probe_port=None,
        network="net_internal",
        host_reachable=False,
        notes="Internal-only PHP 8.4 target reachable exclusively via DMZ tunnel proxy or relay pipeline",
    ),
}

_PROTECTED_BASELINE_FILES = frozenset(
    {
        "index.php",
        "index.jsp",
        "base64_define_class.jsp",
        "application.properties",
    }
)


def is_loopback_host(host: str) -> bool:
    cleaned = host.strip().lower()
    if cleaned in ("localhost", "127.0.0.1", "::1"):
        return True
    try:
        return ipaddress.ip_address(cleaned).is_loopback
    except ValueError:
        return False


def validate_bind_host(host: str, allow_non_loopback: bool = False) -> str:
    if not allow_non_loopback and not is_loopback_host(host):
        raise DeployerError(
            f"refusing non-loopback bind address {host!r}; pass --allow-non-loopback to override",
            status_code=400,
        )
    return host


def validate_filename(filename: str, accepted_extensions: tuple[str, ...]) -> str:
    raw = filename.strip()
    if not raw or "/" in raw or "\\" in raw or ".." in raw:
        raise DeployerError(f"invalid filename {filename!r}: must be a safe basename without path separators")
    if any(ord(ch) < 0x20 or ord(ch) == 0x7F for ch in raw):
        raise DeployerError("invalid filename: control characters are not allowed")
    if not _SAFE_FILENAME_RE.fullmatch(raw):
        raise DeployerError(f"invalid filename {filename!r}: only [A-Za-z0-9._-] characters are allowed")
    if raw in _PROTECTED_BASELINE_FILES:
        raise DeployerError(f"refusing to overwrite protected baseline file: {raw}")
    ext = Path(raw).suffix.lower()
    if accepted_extensions and ext not in accepted_extensions:
        raise DeployerError(
            f"unsupported extension {ext!r}; accepted extensions: {', '.join(accepted_extensions)}"
        )
    return raw


def atomic_write_bytes(dest: Path, data: bytes, advance_mtime_seconds: float = 0.0) -> None:
    dest.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=dest.parent, prefix=dest.name + ".tmp.", delete=False) as handle:
        tmp_path = Path(handle.name)
        try:
            handle.write(data)
            handle.flush()
            os.fsync(handle.fileno())
        except BaseException:
            tmp_path.unlink(missing_ok=True)
            raise
    os.chmod(tmp_path, 0o644)
    os.replace(tmp_path, dest)
    if advance_mtime_seconds > 0:
        future = time.time() + advance_mtime_seconds
        os.utime(dest, (future, future))


def tcp_reachable(host: str, port: int, timeout: float = 1.0) -> bool:
    try:
        with socket.create_connection((host, port), timeout=timeout):
            return True
    except OSError:
        return False


def compile_dotnet_middleware_cs(repo_root: Path, cs_path: Path, out_dir: Path) -> Path:
    proj = repo_root / "tests" / "lab" / "hosts" / "dotnet-middleware" / "NoOneMiddleware.csproj"
    if not proj.is_file():
        raise DeployerError(f"missing middleware csproj: {proj}", status_code=500)
    out_dir.mkdir(parents=True, exist_ok=True)
    docker_cmd = [
        "docker",
        "run",
        "--rm",
        "-v",
        "noone-dotnet-nuget-cache:/root/.nuget/packages",
        "-v",
        f"{repo_root}:/repo",
        "-v",
        f"{cs_path}:/tmp/NoOneMiddleware.cs:ro",
        "-v",
        f"{out_dir}:/out",
        "-w",
        "/repo",
        "mcr.microsoft.com/dotnet/sdk:8.0-alpine",
        "dotnet",
        "build",
        "/repo/tests/lab/hosts/dotnet-middleware/NoOneMiddleware.csproj",
        "-c",
        "Release",
        "-p:MiddlewareSource=/tmp/NoOneMiddleware.cs",
        "-o",
        "/out",
        "--nologo",
        "-v",
        "quiet",
    ]
    proc = None
    if os.environ.get("NOONE_DOTNET_USE_DOCKER") != "1" and shutil.which("dotnet"):
        host_cmd = [
            "dotnet",
            "build",
            str(proj),
            "-c",
            "Release",
            f"-p:MiddlewareSource={cs_path}",
            "-o",
            str(out_dir),
            "--nologo",
            "-v",
            "quiet",
        ]
        proc = subprocess.run(host_cmd, capture_output=True, text=True, cwd=str(repo_root), timeout=180)
        if proc.returncode != 0 and shutil.which("docker"):
            proc = subprocess.run(docker_cmd, capture_output=True, text=True, cwd=str(repo_root), timeout=180)
    else:
        proc = subprocess.run(docker_cmd, capture_output=True, text=True, cwd=str(repo_root), timeout=180)
    if proc.returncode != 0:
        raise DeployerError(f"dotnet middleware compile failed:\n{proc.stdout}\n{proc.stderr}", status_code=500)
    built = out_dir / "NoOneMiddleware.dll"
    if not built.is_file():
        raise DeployerError(f"compiled DLL missing at {built}", status_code=500)
    return built


def _http_get_json(url: str, timeout: float = 5.0) -> dict[str, Any]:
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(url, timeout=timeout) as resp:
        raw = resp.read().decode("utf-8", errors="replace")
    try:
        return json.loads(raw)
    except json.JSONDecodeError:
        return {"raw": raw}


def _http_post_form(url: str, fields: dict[str, str], timeout: float = 15.0) -> tuple[int, str]:
    encoded = urllib.parse.urlencode(fields).encode("utf-8")
    req = urllib.request.Request(
        url,
        data=encoded,
        headers={"Content-Type": "application/x-www-form-urlencoded"},
        method="POST",
    )
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    try:
        with opener.open(req, timeout=timeout) as resp:
            return int(resp.status), resp.read().decode("utf-8", errors="replace")
    except urllib.error.HTTPError as exc:
        return int(exc.code), exc.read().decode("utf-8", errors="replace")


class LabDeployer:
    def __init__(self, config: DeployerConfig | None = None) -> None:
        self.config = config or DeployerConfig()

    @contextlib.contextmanager
    def _maybe_lock(self):
        if os.environ.get("NOONE_LAB_LOCK_HELD") == "1":
            yield
            return
        with with_lab_lock.lab_lock(self.config.repo_root):
            yield

    def _compose_running_services(self) -> list[str]:
        compose_file = self.config.resolved_compose_file
        if not compose_file.is_file() or not shutil.which("docker"):
            return []
        try:
            proc = subprocess.run(
                [
                    "docker",
                    "compose",
                    "-f",
                    str(compose_file),
                    "--profile",
                    "tier0",
                    "ps",
                    "--status",
                    "running",
                    "--services",
                ],
                capture_output=True,
                text=True,
                timeout=10,
            )
            if proc.returncode != 0:
                return []
            return [line.strip() for line in proc.stdout.splitlines() if line.strip()]
        except Exception:
            return []

    def _load_windows_sites(self) -> list[dict[str, Any]]:
        state_dir = self.config.resolved_windows_state_dir
        for filename in ("tier0-manifest.json", "manifest.json"):
            manifest_path = state_dir / filename
            if not manifest_path.is_file():
                continue
            try:
                manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
            except Exception:
                continue
            sites = manifest.get("sites") or []
            entries: list[dict[str, Any]] = []
            for site in sites:
                host = str(site.get("host") or "")
                port = int(site.get("port") or 0)
                reachable = tcp_reachable(host, port, timeout=self.config.probe_timeout) if host and port else False
                entry = dict(site)
                entry["target_id"] = site.get("id", "")
                entry["platform"] = "windows"
                entry["reachable"] = reachable
                entries.append(entry)
            return entries
        return []

    def healthz(self) -> dict[str, Any]:
        services = self._compose_running_services()
        windows_sites = self._load_windows_sites()
        return {
            "ok": True,
            "service": "noone-lab-deployer",
            "running_compose_services": services,
            "tier0_active": "tier0-gateway" in services,
            "windows_targets_configured": len(windows_sites),
            "windows_targets_reachable": sum(1 for s in windows_sites if s.get("reachable")),
        }

    def _render_url(self, template: str, filename: str = "") -> str:
        rendered = template.replace("127.0.0.1", self.config.public_host)
        return rendered.format(filename=filename) if "{filename}" in rendered else rendered

    def catalog(self) -> dict[str, Any]:
        services = set(self._compose_running_services())
        certs_dir = self.config.repo_root / "tests" / "lab" / "certs" / "generated"
        public_host = self.config.public_host

        linux_entries: list[dict[str, Any]] = []
        for spec in LINUX_TARGETS.values():
            if spec.probe_host and spec.probe_port:
                probe_host = public_host if spec.probe_host == "127.0.0.1" else spec.probe_host
                reachable = tcp_reachable(probe_host, spec.probe_port, timeout=self.config.probe_timeout)
            else:
                reachable = "internal-target" in services
            endpoints = {k: self._render_url(v, spec.default_filename) for k, v in spec.endpoint_templates.items()}
            linux_entries.append(
                {
                    "target_id": spec.target_id,
                    "platform": "linux",
                    "runtime": spec.runtime,
                    "tier": spec.tier,
                    "network": spec.network,
                    "host_reachable": spec.host_reachable,
                    "reachable": reachable,
                    "accepted_extensions": list(spec.accepted_extensions),
                    "default_filename": spec.default_filename,
                    "business_url": self._render_url(spec.business_url),
                    "default_endpoints": endpoints,
                    "sandbox_dir": spec.sandbox_dir,
                    "readonly_dir": spec.readonly_dir,
                    "sqlite_db_path": spec.sqlite_db_path,
                    "supports_define_class": bool(spec.define_class_url),
                    "notes": spec.notes,
                }
            )

        windows_entries = self._load_windows_sites()

        return {
            "service": "noone-lab-deployer",
            "public_host": public_host,
            "running_compose_services": sorted(services),
            "linux_targets": linux_entries,
            "windows_targets": windows_entries,
            "databases": [
                {
                    "engine": "postgresql",
                    "host": "pg-lab",
                    "port": 5432,
                    "database": "noonelab",
                    "username": "noone",
                    "password": "noone_pg_pass",
                    "readonly_username": "noone_ro",
                    "readonly_password": "noone_ro_pass",
                    "network": "net_internal",
                    "running": "pg-lab" in services,
                },
                {
                    "engine": "mysql",
                    "host": "mysql-lab",
                    "port": 3306,
                    "database": "noonelab",
                    "username": "noone",
                    "password": "noone_mysql_pass",
                    "root_password": "noone_root_pass",
                    "readonly_username": "noone_ro",
                    "readonly_password": "noone_ro_pass",
                    "network": "net_internal",
                    "running": "mysql-lab" in services,
                },
                {
                    "engine": "sqlite",
                    "path": "/sandbox/noonelab.sqlite3",
                    "network": "local_sandbox",
                    "running": True,
                },
            ],
            "gateways": {
                "ca_cert_path": str(certs_dir / "ca.crt"),
                "other_ca_cert_path": str(certs_dir / "other-ca.crt"),
                "mtls_client_cert_path": str(certs_dir / "client.crt"),
                "mtls_client_key_path": str(certs_dir / "client.key"),
                "mtls_url": f"https://{public_host}:28446/",
                "non_sticky_lb_url": f"http://{public_host}:28091/",
                "strict_carrier_gateway_url": f"http://{public_host}:28092/",
                "buffered_no_ws_url": f"http://{public_host}:28090/",
                "controlled_failure_url": f"http://{public_host}:28089/business-only",
                "redirect_url": f"http://{public_host}:28089/redirect",
            },
            "outbound_proxies": {
                "http": f"http://labproxy:labproxy123@{public_host}:28888",
                "socks5": f"socks5://labproxy:labproxy123@{public_host}:28889",
                "http_reachable": tcp_reachable(public_host, 28888, timeout=self.config.probe_timeout),
                "socks5_reachable": tcp_reachable(public_host, 28889, timeout=self.config.probe_timeout),
            },
            "internal_services": {
                "network": "net_internal",
                "web_pivot": "http://internal-target.lab:8080/",
                "file_server": "http://internal-target.lab:8000/files/",
                "file_small": "http://internal-target.lab:8000/files/small.txt",
                "file_range_4mb": "http://internal-target.lab:8000/files/range-4mb.bin",
                "file_sha256_manifest": "http://internal-target.lab:8000/files/sha256.json",
                "file_slow_chunked": "http://internal-target.lab:8000/files/slow.txt",
                "tcp_ssh_banner": "internal-target.lab:2222",
                "tcp_redis_mock": "internal-target.lab:6379",
                "running": "internal-target" in services,
            },
        }

    def deploy(
        self,
        target_id: str,
        filename: str | None,
        content_bytes: bytes,
        trigger: str = "auto",
    ) -> dict[str, Any]:
        if target_id in LINUX_TARGETS:
            return self._deploy_linux(LINUX_TARGETS[target_id], filename, content_bytes, trigger)
        windows_sites = {site["target_id"]: site for site in self._load_windows_sites()}
        if target_id in windows_sites:
            return self._deploy_windows(windows_sites[target_id], filename, content_bytes)
        raise DeployerError(f"unknown target_id: {target_id}", status_code=404)

    def _deploy_linux(
        self,
        spec: LinuxTargetSpec,
        filename: str | None,
        content_bytes: bytes,
        trigger: str,
    ) -> dict[str, Any]:
        chosen_name = validate_filename(filename or spec.default_filename, spec.accepted_extensions)
        ext = Path(chosen_name).suffix.lower()

        if trigger == "define_class" or ext in (".b64class", ".class"):
            if not spec.define_class_url:
                raise DeployerError(f"target {spec.target_id} does not support define_class trigger")
            define_url = self._render_url(spec.define_class_url)
            b64_text = (
                content_bytes.decode("utf-8").strip()
                if ext == ".b64class"
                else base64.b64encode(content_bytes).decode("ascii")
            )
            status, body = _http_post_form(define_url, {"data": b64_text})
            if status >= 400:
                raise DeployerError(f"define_class failed (HTTP {status}): {body[:500]}", status_code=502)
            return {
                "ok": True,
                "target_id": spec.target_id,
                "mode": "define_class",
                "trigger_url": define_url,
                "http_status": status,
                "response_preview": body[:500],
            }

        deploy_dir = self.config.resolved_runtime_dir / spec.deploy_rel_dir
        deploy_dir.mkdir(parents=True, exist_ok=True)
        sha256_hex = hashlib.sha256(content_bytes).hexdigest()

        if spec.runtime == "dotnet":
            dst_dll = deploy_dir / "NoOneMiddleware.dll"
            if ext == ".cs":
                cs_path = deploy_dir / "NoOneMiddleware.cs"
                atomic_write_bytes(cs_path, content_bytes)
                compiler = self.config.dotnet_compiler or compile_dotnet_middleware_cs
                with tempfile.TemporaryDirectory(prefix="noone-deployer-dotnet-") as tmp_dir:
                    built_dll = compiler(self.config.repo_root, cs_path, Path(tmp_dir))
                    dll_bytes = built_dll.read_bytes()
                atomic_write_bytes(dst_dll, dll_bytes, advance_mtime_seconds=2.0)
                sha256_hex = hashlib.sha256(dll_bytes).hexdigest()
            else:
                atomic_write_bytes(dst_dll, content_bytes, advance_mtime_seconds=2.0)
            deployed_path = str(dst_dll)
            endpoint_filename = "NoOneMiddleware.dll"
        elif spec.runtime == "nodejs":
            dst = deploy_dir / spec.default_filename
            atomic_write_bytes(dst, content_bytes, advance_mtime_seconds=2.0)
            deployed_path = str(dst)
            endpoint_filename = spec.default_filename
            if spec.reload_url:
                reload_url = self._render_url(spec.reload_url)
                try:
                    _http_get_json(reload_url, timeout=5.0)
                except Exception as exc:
                    raise DeployerError(f"ESM reload failed at {reload_url}: {exc}", status_code=502) from exc
        else:
            dst = deploy_dir / chosen_name
            atomic_write_bytes(dst, content_bytes)
            deployed_path = str(dst)
            endpoint_filename = chosen_name

        endpoints = {k: self._render_url(v, endpoint_filename) for k, v in spec.endpoint_templates.items()}
        return {
            "ok": True,
            "target_id": spec.target_id,
            "runtime": spec.runtime,
            "filename": endpoint_filename,
            "deployed_path": deployed_path,
            "sha256": sha256_hex,
            "endpoints": endpoints,
            "business_url": self._render_url(spec.business_url),
        }

    def _deploy_windows(self, site: dict[str, Any], filename: str | None, content_bytes: bytes) -> dict[str, Any]:
        default_name = "noone.asp" if site.get("runtime") == "asp" else "noone.ashx"
        if site.get("profile") == "aspnet-core":
            default_name = "NoOneMiddleware.cs"
        elif site.get("profile") == "iis-aspx":
            default_name = "noone.aspx"
        chosen_name = validate_filename(
            filename or default_name,
            (".asp", ".aspx", ".asmx", ".ashx", ".cs", ".dll"),
        )
        with tempfile.TemporaryDirectory(prefix="noone-deployer-win-") as tmp_dir:
            src = Path(tmp_dir) / chosen_name
            src.write_bytes(content_bytes)
            proc = subprocess.run(
                [
                    sys.executable,
                    str(WINDOWS_LAB_DIR / "lab.py"),
                    "deploy",
                    "--target",
                    site["target_id"],
                    "--file",
                    str(src),
                ],
                capture_output=True,
                text=True,
                cwd=str(self.config.repo_root),
                timeout=360,
            )
            if proc.returncode != 0:
                raise DeployerError(
                    f"windows-lab deploy failed:\n{proc.stdout}\n{proc.stderr}",
                    status_code=502,
                )
        return {
            "ok": True,
            "target_id": site["target_id"],
            "runtime": site.get("runtime"),
            "filename": chosen_name,
            "endpoints": {"http": site.get("endpoint", "")},
            "business_url": site.get("business_url", ""),
        }

    def undeploy(self, target_id: str, filename: str | None = None) -> dict[str, Any]:
        if target_id not in LINUX_TARGETS:
            raise DeployerError(f"unknown linux target_id: {target_id}", status_code=404)
        spec = LINUX_TARGETS[target_id]
        deploy_dir = self.config.resolved_runtime_dir / spec.deploy_rel_dir
        removed: list[str] = []

        if filename:
            safe = validate_filename(filename, spec.accepted_extensions)
            candidates = [deploy_dir / safe]
            if spec.runtime == "dotnet":
                candidates.extend([deploy_dir / "NoOneMiddleware.dll", deploy_dir / "NoOneMiddleware.cs"])
        else:
            candidates = []
            if deploy_dir.is_dir():
                for item in sorted(deploy_dir.iterdir()):
                    if item.is_file() and item.name not in _PROTECTED_BASELINE_FILES:
                        candidates.append(item)

        for path in candidates:
            if path.is_file():
                path.unlink()
                removed.append(path.name)

        if spec.reload_url:
            try:
                _http_get_json(self._render_url(spec.reload_url), timeout=5.0)
            except Exception:
                pass

        return {"ok": True, "target_id": target_id, "removed": sorted(set(removed))}

    def reset(self, scope: str = "all") -> dict[str, Any]:
        allowed = {"all", "files", "databases", "containers", "windows"}
        if scope not in allowed:
            raise DeployerError(f"unsupported reset scope {scope!r}; expected one of {sorted(allowed)}")

        report: dict[str, Any] = {"ok": True, "scope": scope, "steps": {}}
        with self._maybe_lock():
            if scope in ("all", "files"):
                removed_by_target: dict[str, list[str]] = {}
                for target_id in LINUX_TARGETS:
                    res = self.undeploy(target_id)
                    removed_by_target[target_id] = res["removed"]
                env = os.environ.copy()
                env["NOONE_LAB_LOCK_HELD"] = "1"
                proc = subprocess.run(
                    [str(self.config.repo_root / "tests" / "scripts" / "seed-sandbox.sh"), "--tier0"],
                    capture_output=True,
                    text=True,
                    env=env,
                    cwd=str(self.config.repo_root),
                    timeout=180,
                )
                if proc.returncode != 0:
                    raise DeployerError(f"seed-sandbox.sh failed:\n{proc.stdout}\n{proc.stderr}", status_code=500)
                report["steps"]["files"] = {"removed": removed_by_target, "seeded": True}

            if scope in ("all", "databases"):
                report["steps"]["databases"] = self._reset_databases()

            if scope in ("all", "containers"):
                report["steps"]["containers"] = self._restart_containers()

            if scope in ("all", "windows"):
                report["steps"]["windows"] = self._reset_windows()

        return report

    def _reset_databases(self) -> dict[str, Any]:
        compose_file = self.config.resolved_compose_file
        running = set(self._compose_running_services())
        db_report: dict[str, Any] = {}

        if "pg-lab" in running:
            pg_sql = (self.config.repo_root / "tests" / "lab" / "hosts" / "db" / "postgres-init.sql").read_text(encoding="utf-8")
            proc = subprocess.run(
                [
                    "docker",
                    "compose",
                    "-f",
                    str(compose_file),
                    "--profile",
                    "tier0",
                    "exec",
                    "-T",
                    "pg-lab",
                    "psql",
                    "-v",
                    "ON_ERROR_STOP=1",
                    "-U",
                    "noone",
                    "-d",
                    "noonelab",
                ],
                input=pg_sql,
                capture_output=True,
                text=True,
                timeout=60,
            )
            if proc.returncode != 0:
                raise DeployerError(f"pg-lab reset failed:\n{proc.stdout}\n{proc.stderr}", status_code=500)
            db_report["pg-lab"] = "reset"
        else:
            db_report["pg-lab"] = "skipped_not_running"

        if "mysql-lab" in running:
            mysql_sql = (self.config.repo_root / "tests" / "lab" / "hosts" / "db" / "mysql-init.sql").read_text(encoding="utf-8")
            proc = subprocess.run(
                [
                    "docker",
                    "compose",
                    "-f",
                    str(compose_file),
                    "--profile",
                    "tier0",
                    "exec",
                    "-T",
                    "-e",
                    "MYSQL_PWD=noone_root_pass",
                    "mysql-lab",
                    "mysql",
                    "-uroot",
                ],
                input=mysql_sql,
                capture_output=True,
                text=True,
                timeout=60,
            )
            if proc.returncode != 0:
                raise DeployerError(f"mysql-lab reset failed:\n{proc.stdout}\n{proc.stderr}", status_code=500)
            db_report["mysql-lab"] = "reset"
        else:
            db_report["mysql-lab"] = "skipped_not_running"

        return db_report

    def _restart_containers(self) -> dict[str, Any]:
        compose_file = self.config.resolved_compose_file
        running = set(self._compose_running_services())
        stateful = [
            svc
            for svc in ("tomcat10", "tomcat85", "aspnet8", "node22", "node22-esm", "linux-audit")
            if svc in running
        ]
        if not stateful:
            return {"restarted": []}
        proc = subprocess.run(
            ["docker", "compose", "-f", str(compose_file), "--profile", "tier0", "restart", *stateful],
            capture_output=True,
            text=True,
            timeout=180,
        )
        if proc.returncode != 0:
            raise DeployerError(f"container restart failed:\n{proc.stdout}\n{proc.stderr}", status_code=500)
        wait_proc = subprocess.run(
            ["docker", "compose", "-f", str(compose_file), "--profile", "tier0", "up", "-d", "--wait"],
            capture_output=True,
            text=True,
            timeout=180,
        )
        if wait_proc.returncode != 0:
            raise DeployerError(
                f"container health wait failed:\n{wait_proc.stdout}\n{wait_proc.stderr}",
                status_code=500,
            )
        return {"restarted": stateful}

    def _reset_windows(self) -> dict[str, Any]:
        windows_sites = self._load_windows_sites()
        reachable = [s for s in windows_sites if s.get("reachable")]
        if not reachable:
            return {"skipped": "no reachable Windows lab targets"}
        proc = subprocess.run(
            [sys.executable, str(WINDOWS_LAB_DIR / "lab.py"), "reset", "--tier0"],
            capture_output=True,
            text=True,
            cwd=str(self.config.repo_root),
            timeout=240,
        )
        if proc.returncode != 0:
            raise DeployerError(f"windows-lab reset failed:\n{proc.stdout}\n{proc.stderr}", status_code=500)
        return {"reset_sites": [s["target_id"] for s in reachable]}


def make_http_server(deployer: LabDeployer, host: str, port: int, allow_non_loopback: bool = False) -> http.server.ThreadingHTTPServer:
    validate_bind_host(host, allow_non_loopback=allow_non_loopback)

    class DeployerHTTPHandler(http.server.BaseHTTPRequestHandler):
        def log_message(self, format: str, *args) -> None:  # noqa: A002
            return

        def _write_json(self, status: int, payload: dict[str, Any]) -> None:
            raw = (json.dumps(payload, ensure_ascii=False, indent=2) + "\n").encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def _read_json_body(self) -> dict[str, Any]:
            length_raw = self.headers.get("Content-Length")
            if not length_raw or not length_raw.isdigit():
                raise DeployerError("missing or invalid Content-Length header")
            length = int(length_raw)
            if length <= 0 or length > _MAX_BODY_BYTES:
                raise DeployerError(f"request body size must be between 1 and {_MAX_BODY_BYTES} bytes")
            raw = self.rfile.read(length)
            try:
                parsed = json.loads(raw.decode("utf-8"))
            except Exception as exc:
                raise DeployerError(f"invalid JSON body: {exc}") from exc
            if not isinstance(parsed, dict):
                raise DeployerError("request JSON body must be an object")
            return parsed

        def do_GET(self) -> None:  # noqa: N802
            path = urllib.parse.urlsplit(self.path).path
            try:
                if path == "/healthz":
                    self._write_json(200, deployer.healthz())
                    return
                if path == "/api/v1/catalog":
                    self._write_json(200, deployer.catalog())
                    return
                self._write_json(404, {"ok": False, "error": f"unknown route: {path}"})
            except DeployerError as exc:
                self._write_json(exc.status_code, {"ok": False, "error": str(exc)})
            except Exception as exc:
                self._write_json(500, {"ok": False, "error": str(exc)})

        def do_POST(self) -> None:  # noqa: N802
            path = urllib.parse.urlsplit(self.path).path
            try:
                body = self._read_json_body()
                if path == "/api/v1/deploy":
                    target_id = str(body.get("target_id") or "").strip()
                    if not target_id:
                        raise DeployerError("target_id is required")
                    filename = body.get("filename")
                    trigger = str(body.get("trigger") or "auto").strip()
                    if "content_base64" in body and body["content_base64"] is not None:
                        try:
                            data = base64.b64decode(str(body["content_base64"]), validate=True)
                        except Exception as exc:
                            raise DeployerError(f"invalid content_base64: {exc}") from exc
                    elif "content" in body and body["content"] is not None:
                        data = str(body["content"]).encode("utf-8")
                    else:
                        raise DeployerError("content or content_base64 is required")
                    result = deployer.deploy(target_id, filename, data, trigger=trigger)
                    self._write_json(200, result)
                    return

                if path == "/api/v1/undeploy":
                    target_id = str(body.get("target_id") or "").strip()
                    if not target_id:
                        raise DeployerError("target_id is required")
                    result = deployer.undeploy(target_id, body.get("filename"))
                    self._write_json(200, result)
                    return

                if path == "/api/v1/reset":
                    scope = str(body.get("scope") or "all").strip()
                    result = deployer.reset(scope=scope)
                    self._write_json(200, result)
                    return

                self._write_json(404, {"ok": False, "error": f"unknown route: {path}"})
            except DeployerError as exc:
                self._write_json(exc.status_code, {"ok": False, "error": str(exc)})
            except Exception as exc:
                self._write_json(500, {"ok": False, "error": str(exc)})

    return http.server.ThreadingHTTPServer((host, port), DeployerHTTPHandler)


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="NoOne Tier 0 Lab Deployer and Reset Service")
    parser.add_argument(
        "--public-host",
        default=os.environ.get("NOONE_LAB_PUBLIC_HOST", _DEFAULT_HOST),
        help="public host/IP rendered into Linux target URLs (default: NOONE_LAB_PUBLIC_HOST or 127.0.0.1)",
    )
    sub = parser.add_subparsers(dest="command", required=True)

    serve = sub.add_parser("serve", help="run loopback HTTP deployment sidecar")
    serve.add_argument("--host", default=_DEFAULT_HOST)
    serve.add_argument("--port", type=int, default=_DEFAULT_PORT)
    serve.add_argument("--allow-non-loopback", action="store_true")

    cat = sub.add_parser("catalog", help="print live lab target catalog")
    cat.add_argument("--json", action="store_true", dest="as_json")

    dep = sub.add_parser("deploy", help="deploy an artifact file to a lab target")
    dep.add_argument("--target", required=True)
    dep.add_argument("--file", required=True)
    dep.add_argument("--filename", help="override deployed filename")
    dep.add_argument("--trigger", default="auto", choices=["auto", "define_class"])

    undep = sub.add_parser("undeploy", help="remove deployed artifacts from a linux lab target")
    undep.add_argument("--target", required=True)
    undep.add_argument("--filename")

    rst = sub.add_parser("reset", help="reset lab files, databases, containers, and/or windows sites")
    rst.add_argument("--scope", default="all", choices=["all", "files", "databases", "containers", "windows"])

    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    deployer = LabDeployer(DeployerConfig(public_host=args.public_host))
    try:
        if args.command == "serve":
            server = make_http_server(deployer, args.host, args.port, allow_non_loopback=args.allow_non_loopback)
            addr, port = server.server_address[:2]
            print(f"[lab-deployer] listening on http://{addr}:{port}", flush=True)
            try:
                server.serve_forever()
            except KeyboardInterrupt:
                return 0
            finally:
                server.server_close()
            return 0

        if args.command == "catalog":
            data = deployer.catalog()
            if args.as_json:
                print(json.dumps(data, ensure_ascii=False, indent=2))
            else:
                for entry in data["linux_targets"]:
                    state = "UP" if entry["reachable"] else "DOWN"
                    print(f"[{state:4s}] {entry['target_id']:22s} ({entry['runtime']:6s}) {entry['business_url']}")
                for entry in data["windows_targets"]:
                    state = "UP" if entry["reachable"] else "DOWN"
                    print(f"[{state:4s}] {entry['target_id']:22s} ({entry['runtime']:6s}) {entry['business_url']}")
            return 0

        if args.command == "deploy":
            src = Path(args.file).expanduser().resolve()
            if not src.is_file():
                raise DeployerError(f"file does not exist: {src}")
            result = deployer.deploy(args.target, args.filename or src.name, src.read_bytes(), trigger=args.trigger)
            print(json.dumps(result, ensure_ascii=False, indent=2))
            return 0

        if args.command == "undeploy":
            result = deployer.undeploy(args.target, args.filename)
            print(json.dumps(result, ensure_ascii=False, indent=2))
            return 0

        if args.command == "reset":
            result = deployer.reset(scope=args.scope)
            print(json.dumps(result, ensure_ascii=False, indent=2))
            return 0
    except DeployerError as exc:
        print(f"[lab-deployer] {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
