from __future__ import annotations

import datetime
import os
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request
import zipfile
from pathlib import Path

_SCRIPT_DIR = str(Path(__file__).resolve().parent)
if _SCRIPT_DIR not in sys.path:
    sys.path.insert(0, _SCRIPT_DIR)

from lab_manifest import (
    DOTNET_PUBLISH_TIMEOUT_SECONDS,
    HOSTING_BUNDLE_URL,
    HOSTING_BUNDLE_VERSION,
    HOST_PROJECT,
    HOST_PUBLISH_DIR,
    HOST_ZIP,
    LOCAL_HOSTING_BUNDLE,
    LOCAL_UPLOADS_DIR,
    LabError,
    REMOTE_HOSTING_BUNDLE,
    REMOTE_HOST_DIR,
    REPO_ROOT,
    normalize_output,
    parse_marked_json,
    ps_quote,
    remote_path,
    write_log,
)
from ssh_transport import RemoteLab, upload_scripts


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


def host_can_reach_url(lab: RemoteLab, host: str, url: str) -> bool:
    script = f"""
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
try {{
    $req = [Net.WebRequest]::Create({ps_quote(url)})
    $req.Method = 'HEAD'
    $req.Timeout = 5000
    $req.Proxy = $null
    $resp = $req.GetResponse()
    $resp.Close()
    Write-Output 'NOONE_LAB_URL_OK=yes'
}} catch {{
    Write-Output 'NOONE_LAB_URL_OK=no'
}}
"""
    try:
        stdout, _ = lab.run_powershell(host, script, timeout=30)
        return "NOONE_LAB_URL_OK=yes" in normalize_output(stdout).splitlines()
    except LabError:
        return False


def provision_one(lab: RemoteLab, host: str, bundle_path: Path | None, skip_hosting_bundle: bool) -> dict:
    try:
        upload_scripts(lab, host, ["provision.ps1"])
        arguments = ["-InstallNetFx3"]
        if not skip_hosting_bundle and not host_has_aspnet_core_8(lab, host):
            if host_can_reach_url(lab, host, HOSTING_BUNDLE_URL):
                print(
                    f"[provision] {host}: downloading ASP.NET Core Hosting Bundle {HOSTING_BUNDLE_VERSION} directly on target host"
                )
            else:
                if bundle_path is None:
                    raise LabError("local hosting bundle is unavailable")
                print(f"[provision] {host}: uploading ASP.NET Core Hosting Bundle {HOSTING_BUNDLE_VERSION}")
                lab.upload_file(host, REMOTE_HOSTING_BUNDLE, bundle_path, timeout=900)
                arguments.extend(["-HostingBundlePath", ps_quote(REMOTE_HOSTING_BUNDLE)])
        elif skip_hosting_bundle:
            arguments.append("-SkipHostingBundle")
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


def build_host_payload(timeout: int = DOTNET_PUBLISH_TIMEOUT_SECONDS) -> None:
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
    try:
        proc = subprocess.run(
            command,
            capture_output=True,
            text=True,
            env=env,
            cwd=str(REPO_ROOT),
            timeout=timeout,
        )
    except subprocess.TimeoutExpired as exc:
        raise LabError(f"dotnet publish timed out after {timeout}s") from exc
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

    HOST_ZIP.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(
        dir=HOST_ZIP.parent, prefix=HOST_ZIP.name + ".", delete=False
    ) as tmp_handle:
        tmp_zip = Path(tmp_handle.name)
    try:
        with zipfile.ZipFile(tmp_zip, "w", compression=zipfile.ZIP_DEFLATED) as archive:
            for path in sorted(HOST_PUBLISH_DIR.rglob("*")):
                if path.is_file():
                    archive.write(path, path.relative_to(HOST_PUBLISH_DIR).as_posix())
        os.replace(tmp_zip, HOST_ZIP)
    except BaseException:
        tmp_zip.unlink(missing_ok=True)
        raise


def feature_state(host_result: dict, name: str) -> str:
    features = host_result.get("iis_features") or {}
    return str(features.get(name, "Unavailable"))


def dotnet_has_aspnet_core_8(host_result: dict) -> bool:
    for runtime in host_result.get("dotnet_runtimes") or []:
        if str(runtime).startswith("Microsoft.AspNetCore.App 8."):
            return True
    return False


def site_specs(host_result: dict, include_tier0: bool = False) -> tuple[list[dict], list[dict]]:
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
                "site_mode": "dotnet",
                "enable_32bit": False,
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
                "site_mode": "dotnet",
                "enable_32bit": False,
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
                    "site_mode": "dotnet",
                    "enable_32bit": False,
                }
            )
    else:
        reason = "ASP.NET Core 8 runtime or AspNetCoreModuleV2 is unavailable"
        unavailable.append({"name": "aspnet-core-inprocess", "reason": reason})
        unavailable.append({"name": "aspnet-core-outofprocess", "reason": reason})

    if include_tier0:
        if feature_state(host_result, "Web-ASP") == "Installed":
            for name, port, enable_32bit in (
                ("iis-classic-asp-x64", 8085, False),
                ("iis-classic-asp-x86", 8086, True),
            ):
                specs.append(
                    {
                        "name": name,
                        "port": port,
                        "profile": "standalone",
                        "runtime": "asp",
                        "managed_runtime_version": "none",
                        "managed_runtime_requested": "No Managed Code",
                        "hosting_model": "",
                        "business_path": "/business.asp",
                        "host_source": "",
                        "site_mode": "asp",
                        "enable_32bit": enable_32bit,
                    }
                )
        else:
            unavailable.append({"name": "iis-classic-asp-x64", "reason": "Web-ASP is not installed"})
            unavailable.append({"name": "iis-classic-asp-x86", "reason": "Web-ASP is not installed"})

        if feature_state(host_result, "Web-Asp-Net45") == "Installed":
            specs.append(
                {
                    "name": "iis-webforms-ws-v4",
                    "port": 8087,
                    "profile": "iis-aspx",
                    "runtime": "dotnet",
                    "managed_runtime_version": "v4.0",
                    "managed_runtime_requested": "v4.0",
                    "hosting_model": "",
                    "business_path": "/business.txt",
                    "host_source": "",
                    "site_mode": "dotnet-webforms",
                    "enable_32bit": False,
                }
            )
        else:
            unavailable.append({"name": "iis-webforms-ws-v4", "reason": "Web-Asp-Net45 is not installed"})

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


def _deploy_aspnet_host(lab: RemoteLab, host: str, specs: list[dict], host_zip_ready: bool) -> None:
    upload_scripts(lab, host, ["create-site.ps1", "control-site.ps1", "deploy-host.ps1"])
    if not any(spec["profile"] == "aspnet-core" for spec in specs):
        return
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


def _default_endpoint_for_spec(host: str, spec: dict) -> str:
    port = spec["port"]
    profile = spec["profile"]
    if spec["runtime"] == "asp":
        return f"http://{host}:{port}/noone.asp"
    if profile == "iis-ashx":
        return f"http://{host}:{port}/noone.ashx"
    if profile == "iis-aspx":
        return f"http://{host}:{port}/noone.aspx"
    return f"http://{host}:{port}{spec['business_path']}"


def _build_site_entry(host: str, host_result: dict, spec: dict) -> dict:
    return {
        "id": f"{host.replace('.', '-')}-{spec['port']}-{spec['name']}",
        "name": spec["name"],
        "host": host,
        "hostname": host_result.get("hostname", ""),
        "os_caption": host_result.get("os_caption", ""),
        "os_build": int(host_result.get("os_build") or 0),
        "profile": spec["profile"],
        "runtime": spec["runtime"],
        "site_mode": spec.get("site_mode", "dotnet"),
        "enable_32bit": bool(spec.get("enable_32bit", False)),
        "managed_runtime_version": spec["managed_runtime_version"],
        "managed_runtime_requested": spec["managed_runtime_requested"],
        "hosting_model": spec["hosting_model"],
        "port": spec["port"],
        "business_url": f"http://{host}:{spec['port']}{spec['business_path']}",
        "endpoint": _default_endpoint_for_spec(host, spec),
        "ready": False,
    }


def _create_single_site(lab: RemoteLab, host: str, host_result: dict, spec: dict) -> tuple[dict, str | None]:
    arguments = [
        "-Name",
        ps_quote(spec["name"]),
        "-Port",
        str(spec["port"]),
        "-ManagedRuntimeVersion",
        ps_quote(spec["managed_runtime_version"]),
        "-SiteMode",
        ps_quote(spec.get("site_mode", "dotnet")),
    ]
    if spec.get("enable_32bit"):
        arguments.append("-Enable32Bit")
    if spec["hosting_model"]:
        arguments.extend(["-HostingModel", ps_quote(spec["hosting_model"])])
    if spec["host_source"]:
        arguments.extend(["-HostSource", ps_quote(spec["host_source"])])

    site_entry = _build_site_entry(host, host_result, spec)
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
        site_entry["sandbox_path"] = create_result.get("sandbox_path", "")
        wait_business_ready(site_entry["business_url"])
        site_entry["ready"] = True
        return site_entry, None
    except Exception as exc:
        site_entry["error"] = str(exc)
        return site_entry, f"{spec['name']}: {exc}"


def prepare_one_host(lab: RemoteLab, entry: dict, host_zip_ready: bool, include_tier0: bool = False) -> dict:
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
    specs, unavailable = site_specs(host_result, include_tier0=include_tier0)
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
        _deploy_aspnet_host(lab, host, specs, host_zip_ready)
    except Exception as exc:
        outcome["ok"] = False
        outcome["errors"].append(str(exc))
        return outcome

    for spec in specs:
        site_entry, err = _create_single_site(lab, host, host_result, spec)
        if err:
            outcome["errors"].append(err)
        outcome["sites"].append(site_entry)

    return outcome


def build_manifest_from_outcomes(outcomes: list[dict]) -> dict:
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
    return {
        "version": 1,
        "generated_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "hosts": manifest_hosts,
        "sites": all_sites,
    }
