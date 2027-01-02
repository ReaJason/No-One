#!/usr/bin/env python3

from __future__ import annotations

import argparse
import concurrent.futures
import json
import os
import re
import subprocess
import sys
import tempfile
import urllib.parse
import uuid
from pathlib import Path

_SCRIPT_DIR = str(Path(__file__).resolve().parent)
if _SCRIPT_DIR not in sys.path:
    sys.path.insert(0, _SCRIPT_DIR)

from host_prepare import (
    build_host_payload,
    build_manifest_from_outcomes,
    direct_http_get,
    dotnet_has_aspnet_core_8,
    ensure_hosting_bundle_local,
    feature_state,
    host_has_aspnet_core_8,
    prepare_one_host,
    provision_one,
    site_specs,
    validate_windows_executable,
    wait_business_ready,
)
from lab_manifest import (
    DEFAULT_GO_TEST_TIMEOUT_SECONDS,
    DOTNET_PUBLISH_TIMEOUT_SECONDS,
    HOSTING_BUNDLE_URL,
    HOSTING_BUNDLE_VERSION,
    HOST_PROJECT,
    HOST_PUBLISH_DIR,
    HOST_ZIP,
    KNOWN_HOSTS_PATH,
    LOCAL_HOSTING_BUNDLE,
    LOCAL_UPLOADS_DIR,
    LOGS_DIR,
    LabConfig,
    LabError,
    MANIFEST_PATH,
    PREPARE_REPORT_PATH,
    PROVISION_REPORT_PATH,
    REMOTE_HOSTING_BUNDLE,
    REMOTE_HOST_DIR,
    REMOTE_ROOT,
    REMOTE_SCRIPTS,
    REMOTE_UPLOADS,
    REPO_ROOT,
    RESULT_BEGIN,
    RESULT_END,
    SCRIPT_DIR,
    STATE_DIR,
    TIER0_MANIFEST_PATH,
    UPLOAD_HASH_PREFIX,
    atomic_write_text,
    default_results_path,
    ensure_state_dirs,
    filter_manifest_sites,
    find_site,
    load_config,
    normalize_output,
    parse_go_timeout_seconds,
    parse_marked_json,
    ps_quote,
    read_json,
    remote_path,
    split_hosts,
    tunneled_manifest,
    write_json,
    write_log,
)
from ssh_transport import (
    RemoteLab,
    allocate_loopback_port,
    format_tunnel_destination,
    start_site_tunnels,
    stop_process,
    tcp_connectable,
    upload_scripts,
    wait_for_loopback_tunnels,
)

__all__ = [
    "DEFAULT_GO_TEST_TIMEOUT_SECONDS",
    "DOTNET_PUBLISH_TIMEOUT_SECONDS",
    "HOSTING_BUNDLE_URL",
    "HOSTING_BUNDLE_VERSION",
    "HOST_PROJECT",
    "HOST_PUBLISH_DIR",
    "HOST_ZIP",
    "KNOWN_HOSTS_PATH",
    "LOCAL_HOSTING_BUNDLE",
    "LOCAL_UPLOADS_DIR",
    "LOGS_DIR",
    "LabConfig",
    "LabError",
    "MANIFEST_PATH",
    "PREPARE_REPORT_PATH",
    "PROVISION_REPORT_PATH",
    "REMOTE_HOSTING_BUNDLE",
    "REMOTE_HOST_DIR",
    "REMOTE_ROOT",
    "REMOTE_SCRIPTS",
    "REMOTE_UPLOADS",
    "REPO_ROOT",
    "RESULT_BEGIN",
    "RESULT_END",
    "RemoteLab",
    "SCRIPT_DIR",
    "STATE_DIR",
    "TIER0_MANIFEST_PATH",
    "UPLOAD_HASH_PREFIX",
    "allocate_loopback_port",
    "atomic_write_text",
    "build_host_payload",
    "build_manifest_from_outcomes",
    "build_parser",
    "cmd_control",
    "cmd_deploy",
    "cmd_prepare",
    "cmd_provision",
    "cmd_reset",
    "cmd_run",
    "compile_aspnet_middleware_cs",
    "resolve_deploy_action",
    "default_results_path",
    "direct_http_get",
    "dotnet_has_aspnet_core_8",
    "ensure_hosting_bundle_local",
    "ensure_state_dirs",
    "feature_state",
    "filter_manifest_sites",
    "find_site",
    "format_tunnel_destination",
    "host_has_aspnet_core_8",
    "load_config",
    "main",
    "normalize_output",
    "parse_go_timeout_seconds",
    "parse_marked_json",
    "prepare_one_host",
    "provision_one",
    "ps_quote",
    "read_json",
    "remote_path",
    "site_specs",
    "split_hosts",
    "start_site_tunnels",
    "stop_process",
    "tcp_connectable",
    "tunneled_manifest",
    "upload_scripts",
    "validate_windows_executable",
    "wait_business_ready",
    "wait_for_loopback_tunnels",
    "write_json",
    "write_log",
]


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


def _select_provision_entries(report_path: Path, config: LabConfig, requested_hosts: list[str] | None) -> list[dict]:
    if not report_path.is_file():
        raise LabError(f"provision report does not exist: {report_path}; run provision first")
    report = read_json(report_path)
    entries = report.get("hosts") or []
    if not entries:
        raise LabError(f"provision report contains no hosts: {report_path}")
    hosts = set(config.hosts)
    selected_entries = [entry for entry in entries if entry.get("host") in hosts]
    if requested_hosts:
        missing = [host for host in requested_hosts if host not in config.hosts]
        if missing:
            raise LabError("requested host is not present in lab configuration: " + ", ".join(missing))
        selected = set(requested_hosts)
        selected_entries = [entry for entry in selected_entries if entry.get("host") in selected]
    if not selected_entries:
        raise LabError("no provisioned hosts matched the prepare request")
    return selected_entries


def _baseline_privilege_manifest(manifest: dict) -> dict:
    baseline_profiles = {"iis-ashx", "aspnet-core"}
    filtered = json.loads(json.dumps(manifest))
    filtered["sites"] = [
        site
        for site in filtered.get("sites") or []
        if site.get("runtime") == "dotnet" and site.get("profile") in baseline_profiles
    ]
    by_host: dict[str, list[dict]] = {}
    for site in filtered["sites"]:
        by_host.setdefault(site["host"], []).append(site)
    for host in filtered.get("hosts") or []:
        host["sites"] = by_host.get(host["host"], [])
    return filtered


def cmd_prepare(args) -> int:
    provision_report_path = Path(args.provision_report).expanduser() if args.provision_report else PROVISION_REPORT_PATH
    include_tier0 = bool(getattr(args, "tier0", False))
    config = load_config()
    selected_entries = _select_provision_entries(provision_report_path, config, args.host)

    print("[prepare] publishing ASP.NET Core IIS host")
    build_host_payload()
    print(f"[prepare] host package: {HOST_ZIP}")

    outcomes = []
    with RemoteLab(config) as lab:
        with concurrent.futures.ThreadPoolExecutor(max_workers=min(4, len(selected_entries))) as pool:
            futures = [pool.submit(prepare_one_host, lab, entry, True, include_tier0) for entry in selected_entries]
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
    full_manifest = build_manifest_from_outcomes(outcomes)
    baseline_manifest = _baseline_privilege_manifest(full_manifest) if include_tier0 else full_manifest
    write_json(MANIFEST_PATH, baseline_manifest)
    if include_tier0:
        write_json(TIER0_MANIFEST_PATH, full_manifest)
        print(f"[prepare] tier0 manifest: {TIER0_MANIFEST_PATH}")
    write_json(PREPARE_REPORT_PATH, {"hosts": outcomes, "manifest": str(MANIFEST_PATH)})
    print(f"[prepare] manifest: {MANIFEST_PATH}")
    print(f"[prepare] report: {PREPARE_REPORT_PATH}")

    if not full_manifest["sites"]:
        print("[prepare] no ready IIS sites were created", file=sys.stderr)
        return 1
    failed_hosts = [outcome for outcome in outcomes if not outcome.get("ok") or outcome.get("errors")]
    return 1 if failed_hosts else 0


def resolve_deploy_action(site: dict, filename: str) -> tuple[str, bool]:
    ext = Path(filename).suffix.lower()
    if ext == ".asp":
        return "deploy-asp", False
    if ext == ".aspx":
        return "deploy-aspx", False
    if ext == ".asmx":
        return "deploy-asmx", False
    if ext == ".ashx":
        return "deploy-ashx", False
    if ext == ".dll":
        return "deploy-middleware", False
    if ext == ".cs":
        if site.get("profile") == "aspnet-core":
            return "deploy-middleware", True
        return "deploy-appcode", False
    if site.get("runtime") == "asp":
        return "deploy-asp", False
    if site.get("profile") == "iis-ashx":
        return "deploy-ashx", False
    if site.get("profile") == "iis-aspx":
        return "deploy-aspx", False
    return "deploy-middleware", False


def compile_aspnet_middleware_cs(cs_source: Path, out_dir: Path) -> Path:
    proj = REPO_ROOT / "tests" / "lab" / "hosts" / "dotnet-middleware" / "NoOneMiddleware.csproj"
    if not proj.is_file():
        raise LabError(f"middleware build project does not exist: {proj}")
    out_dir.mkdir(parents=True, exist_ok=True)
    proc = subprocess.run(
        [
            "dotnet",
            "build",
            str(proj),
            "-c",
            "Release",
            f"-p:MiddlewareSource={cs_source}",
            "-o",
            str(out_dir),
            "--nologo",
            "-v",
            "quiet",
        ],
        capture_output=True,
        text=True,
        cwd=str(REPO_ROOT),
        timeout=180,
    )
    if proc.returncode != 0:
        raise LabError(f"compile NoOneMiddleware.cs failed:\n{proc.stdout}\n{proc.stderr}")
    built = out_dir / "NoOneMiddleware.dll"
    if not built.is_file():
        raise LabError(f"compiled middleware DLL missing: {built}")
    return built


def _load_manifest_for_target(target_id: str, manifest_override: str | None = None) -> tuple[dict, dict]:
    if manifest_override:
        manifest = read_json(Path(manifest_override).expanduser())
        return manifest, find_site(manifest, target_id)
    for candidate in (TIER0_MANIFEST_PATH, MANIFEST_PATH):
        if candidate.is_file():
            manifest = read_json(candidate)
            try:
                return manifest, find_site(manifest, target_id)
            except LabError:
                continue
    raise LabError(f"target not found in Windows lab manifests: {target_id}")


def cmd_deploy(args) -> int:
    _, site = _load_manifest_for_target(args.target, getattr(args, "manifest", None))
    source = Path(args.file).expanduser().resolve()
    if not source.is_file():
        raise LabError(f"deploy source does not exist: {source}")

    safe_name = re.sub(r"[^A-Za-z0-9._-]", "_", source.name)
    if not safe_name:
        raise LabError("deploy source has no usable filename")
    action, needs_cs_compile = resolve_deploy_action(site, safe_name)

    with tempfile.TemporaryDirectory(prefix="noone-winlab-deploy-") as temp_dir:
        upload_source = source
        upload_name = safe_name
        if needs_cs_compile:
            upload_source = compile_aspnet_middleware_cs(source, Path(temp_dir) / "out")
            upload_name = upload_source.name
        remote_source = remote_path("uploads", uuid.uuid4().hex, upload_name)

        config = load_config()
        with RemoteLab(config) as lab:
            upload_scripts(lab, site["host"], ["control-site.ps1"])
            lab.upload_bytes(site["host"], remote_source, upload_source.read_bytes(), timeout=300)
            ps_args = [
                "-Name",
                ps_quote(site["name"]),
                "-Action",
                ps_quote(action),
                "-Source",
                ps_quote(remote_source),
            ]
            if action in ("deploy-asp", "deploy-aspx", "deploy-asmx", "deploy-appcode"):
                ps_args.extend(["-DestName", ps_quote(safe_name)])
            stdout, stderr = lab.run_ps1(site["host"], "control-site.ps1", ps_args, timeout=300)
            write_log(
                f"{site['host']}-deploy-{site['name']}.log",
                stdout + ("\n[stderr]\n" + stderr if stderr else ""),
            )
            result = parse_marked_json(stdout)
            if not result.get("ok"):
                raise LabError(f"site deployment failed: {result}")
            wait_business_ready(site["business_url"], timeout=30)
            if action in ("deploy-ashx", "deploy-asp", "deploy-aspx", "deploy-asmx"):
                deployed_name = "noone.ashx" if action == "deploy-ashx" else safe_name
                warmup_url = urllib.parse.urljoin(site["business_url"], deployed_name)
                status, body = direct_http_get(warmup_url, timeout=30.0)
                if status >= 500:
                    raise LabError(f"deployed endpoint warmup returned HTTP {status}: {body[:300]}")
    print(json.dumps(result, ensure_ascii=False, indent=2))
    return 0


def cmd_reset(args) -> int:
    manifest_path = TIER0_MANIFEST_PATH if getattr(args, "tier0", False) and TIER0_MANIFEST_PATH.is_file() else MANIFEST_PATH
    if not manifest_path.is_file():
        raise LabError(f"manifest does not exist: {manifest_path}")
    manifest = read_json(manifest_path)
    targets = filter_manifest_sites(manifest, args.target or []).get("sites") or []
    if not targets:
        raise LabError("manifest contains no sites to reset")
    config = load_config()
    results = []
    with RemoteLab(config) as lab:
        uploaded_hosts: set[str] = set()
        for site in targets:
            host = site["host"]
            if host not in uploaded_hosts:
                upload_scripts(lab, host, ["control-site.ps1"])
                uploaded_hosts.add(host)
            stdout, stderr = lab.run_ps1(
                host,
                "control-site.ps1",
                ["-Name", ps_quote(site["name"]), "-Action", ps_quote("reset-site")],
                timeout=120,
            )
            write_log(
                f"{host}-reset-{site['name']}.log",
                stdout + ("\n[stderr]\n" + stderr if stderr else ""),
            )
            parsed = parse_marked_json(stdout)
            results.append({"site_id": site["id"], "result": parsed})
            if not parsed.get("ok"):
                raise LabError(f"site reset failed for {site['id']}: {parsed}")
    print(json.dumps({"ok": True, "reset": results}, ensure_ascii=False, indent=2))
    return 0


def cmd_control(args) -> int:
    site = None
    if args.target:
        _, site = _load_manifest_for_target(args.target)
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


def _run_go_test(command: list[str], env: dict[str, str], timeout_seconds: int) -> int:
    try:
        proc = subprocess.run(command, env=env, cwd=str(REPO_ROOT), timeout=timeout_seconds)
    except subprocess.TimeoutExpired as exc:
        raise LabError(f"go test timed out after {timeout_seconds}s") from exc
    return proc.returncode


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
    timeout_seconds = parse_go_timeout_seconds(args.timeout)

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
        if not use_tunnel:
            if args.site:
                manifest_path = Path(temp_dir) / "manifest.json"
                write_json(manifest_path, selected_manifest)
                env["NOONE_WINDOWS_LAB_MANIFEST"] = str(manifest_path)
            return _run_go_test(command, env, timeout_seconds)

        print("[run] direct site probe unavailable; using SSH loopback tunnels")
        config = load_config()
        with RemoteLab(config) as lab:
            tunneled, processes = start_site_tunnels(lab, selected_manifest)
            try:
                manifest_path = Path(temp_dir) / "manifest.json"
                write_json(manifest_path, tunneled)
                env["NOONE_WINDOWS_LAB_MANIFEST"] = str(manifest_path)
                return _run_go_test(command, env, timeout_seconds)
            finally:
                for process in processes:
                    stop_process(process)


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
    prepare.add_argument("--tier0", action="store_true", help="include Tier 0 Classic ASP and WebForms sites")
    prepare.set_defaults(func=cmd_prepare)

    deploy = subparsers.add_parser("deploy", help="deploy generated handler, script, or middleware to a lab site")
    deploy.add_argument("--target", required=True)
    deploy.add_argument("--file", required=True)
    deploy.add_argument("--manifest", help="optional explicit manifest JSON path")
    deploy.set_defaults(func=cmd_deploy)

    reset = subparsers.add_parser("reset", help="remove deployed artifacts, restore sandboxes, and recycle app pools")
    reset.add_argument("--tier0", action="store_true", help="reset sites listed in tier0-manifest.json")
    reset.add_argument("--target", action="append", help="limit reset to specific manifest site IDs")
    reset.set_defaults(func=cmd_reset)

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
            "reset-site",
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
