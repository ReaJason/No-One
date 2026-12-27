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
    "cmd_run",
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


def cmd_prepare(args) -> int:
    provision_report_path = Path(args.provision_report).expanduser() if args.provision_report else PROVISION_REPORT_PATH
    config = load_config()
    selected_entries = _select_provision_entries(provision_report_path, config, args.host)

    print("[prepare] publishing ASP.NET Core IIS host")
    build_host_payload()
    print(f"[prepare] host package: {HOST_ZIP}")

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
    manifest = build_manifest_from_outcomes(outcomes)
    write_json(MANIFEST_PATH, manifest)
    write_json(PREPARE_REPORT_PATH, {"hosts": outcomes, "manifest": str(MANIFEST_PATH)})
    print(f"[prepare] manifest: {MANIFEST_PATH}")
    print(f"[prepare] report: {PREPARE_REPORT_PATH}")

    if not manifest["sites"]:
        print("[prepare] no ready IIS sites were created", file=sys.stderr)
        return 1
    failed_hosts = [outcome for outcome in outcomes if not outcome.get("ok") or outcome.get("errors")]
    return 1 if failed_hosts else 0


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
