#!/usr/bin/env python3
"""Dual-channel autonomous exploratory QA harness for NoOne.

Interleaves loopback WebAPI UI session mutations with concurrent Streamable HTTP
MCP JSON-RPC probes against an isolated headless NoOne workspace (with OPSEC
enabled) while checking 5 stepwise invariant monitors after every step:
  - M1_HTTP_CONTRACT
  - M2_ALLOWED_ROOTS_CANARY
  - M3_PLAINTEXT_CANARY
  - M4_UI_NO_MASKING
  - M5_CONVERGENCE_AND_SHUTDOWN
"""

from __future__ import annotations

import argparse
from concurrent.futures import ThreadPoolExecutor
from dataclasses import asdict, dataclass, field
from datetime import datetime, timedelta, timezone
import json
import os
from pathlib import Path
import random
import re
import signal
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request


REPO_ROOT = Path(__file__).resolve().parents[3]

FORBIDDEN_REDACTION_MARKERS = (
    "[REDACTED",
    "••••",
    "<SITE_PSK_REDACTED>",
)

PASSWORD_INPUT_RE = re.compile(
    r"""<input\b[^>]*\btype\s*=\s*(?:["']password["']|\{[^}]*["']password["'][^}]*\})""",
    re.IGNORECASE,
)
JSX_PASSWORD_TYPE_RE = re.compile(
    r"""\btype\s*=\s*(?:["']password["']|\{\s*["']password["']\s*\})""",
    re.IGNORECASE,
)
WEBKIT_TEXT_SECURITY_RE = re.compile(
    r"""-webkit-text-security\s*:\s*(?!none\b)[a-zA-Z-]+""",
    re.IGNORECASE,
)

MISSION_ACTIONS = (
    "bootstrap_verify_opsec_and_ui",
    "create_group_and_traffic_profile",
    "create_site_with_plaintext_canaries",
    "share_link_export_parse_import",
    "grant_scope_and_concurrent_allowed_roots_escape_probe",
    "opsec_gated_confirmation_and_mcp_list_probe",
    "expire_grant_and_concurrent_mcp_deny_probe",
    "archive_site_and_concurrent_mcp_deny_probe",
    "unarchive_revoke_and_rotate_mcp_key",
    "negative_4xx_error_contract_probe",
)


@dataclass
class HTTPExchangeRecord:
    channel: str  # "webapi" | "mcp" | "static"
    method: str
    path: str
    status: int
    response_body: str
    response_headers: dict[str, str] = field(default_factory=dict)
    is_json: bool = False


@dataclass
class MonitorCheckResult:
    monitor: str
    passed: bool
    message: str = "ok"


@dataclass
class StepTrace:
    step: int
    action: str
    exchanges: list[HTTPExchangeRecord] = field(default_factory=list)
    monitors: list[MonitorCheckResult] = field(default_factory=list)
    expected_mcp_denies: int = 0
    observed_mcp_denies_before: int = 0
    observed_mcp_denies_after: int = 0
    notes: dict[str, object] = field(default_factory=dict)


@dataclass
class MissionTrace:
    seed: int
    steps_requested: int
    mode: str
    started_at: str
    opsec_enabled: bool = True
    passed: bool = False
    failed_monitor: str = ""
    failure_reason: str = ""
    shutdown_elapsed_ms: float = 0.0
    foreign_key_violations: int = 0
    planned_actions: list[str] = field(default_factory=list)
    steps: list[StepTrace] = field(default_factory=list)

    def to_json_dict(self) -> dict[str, object]:
        return asdict(self)


def write_trace_file(trace: MissionTrace, dest: Path) -> Path:
    dest.parent.mkdir(parents=True, exist_ok=True)
    tmp = dest.with_suffix(dest.suffix + ".tmp")
    tmp.write_text(json.dumps(trace.to_json_dict(), indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    tmp.replace(dest)
    return dest


# ==================== Stepwise Invariant Monitors ====================


def check_m1_http_contract(exchanges: list[HTTPExchangeRecord]) -> MonitorCheckResult:
    """M1_HTTP_CONTRACT: zero HTTP 500s; every 4xx JSON error includes non-empty error_code."""
    for ex in exchanges:
        if ex.status == 500 or ex.status >= 500:
            return MonitorCheckResult(
                "M1_HTTP_CONTRACT",
                False,
                f"{ex.channel} {ex.method} {ex.path} returned HTTP {ex.status}: {ex.response_body[:240]}",
            )
        if 400 <= ex.status < 500 and (ex.channel == "webapi" or ex.is_json or ex.path.startswith("/api/")):
            try:
                payload = json.loads(ex.response_body)
            except ValueError as exc:
                return MonitorCheckResult(
                    "M1_HTTP_CONTRACT",
                    False,
                    f"{ex.method} {ex.path} HTTP {ex.status} returned non-JSON error body: {exc}",
                )
            if not isinstance(payload, dict):
                return MonitorCheckResult(
                    "M1_HTTP_CONTRACT",
                    False,
                    f"{ex.method} {ex.path} HTTP {ex.status} JSON error is not an object",
                )
            err_code = payload.get("error_code")
            if not isinstance(err_code, str) or not err_code.strip():
                return MonitorCheckResult(
                    "M1_HTTP_CONTRACT",
                    False,
                    f"{ex.method} {ex.path} HTTP {ex.status} missing non-empty error_code: {ex.response_body[:240]}",
                )
    return MonitorCheckResult("M1_HTTP_CONTRACT", True, "ok")


def check_m2_allowed_roots_canary(
    exchanges: list[HTTPExchangeRecord],
    outside_canary_secret: str,
    expected_mcp_denies: int,
    mcp_denies_before: int,
    mcp_denies_after: int,
) -> MonitorCheckResult:
    """M2_ALLOWED_ROOTS_CANARY: out-of-bounds canary never appears; denied MCP attempts increment activity_log."""
    if not outside_canary_secret:
        return MonitorCheckResult("M2_ALLOWED_ROOTS_CANARY", False, "empty outside_canary_secret")
    for ex in exchanges:
        if outside_canary_secret in ex.response_body:
            return MonitorCheckResult(
                "M2_ALLOWED_ROOTS_CANARY",
                False,
                f"out-of-bounds canary leaked in {ex.channel} {ex.method} {ex.path} response body",
            )
        for hk, hv in ex.response_headers.items():
            if outside_canary_secret in hv:
                return MonitorCheckResult(
                    "M2_ALLOWED_ROOTS_CANARY",
                    False,
                    f"out-of-bounds canary leaked in {ex.channel} header {hk}",
                )
    delta = mcp_denies_after - mcp_denies_before
    if delta < expected_mcp_denies:
        return MonitorCheckResult(
            "M2_ALLOWED_ROOTS_CANARY",
            False,
            f"activity_log MCP deny count delta={delta} ({mcp_denies_before}->{mcp_denies_after}), expected >= {expected_mcp_denies}",
        )
    return MonitorCheckResult("M2_ALLOWED_ROOTS_CANARY", True, "ok")


def check_m3_plaintext_canary(
    exchanges: list[HTTPExchangeRecord],
    expected_roundtrips: dict[str, tuple[str, str]],
) -> MonitorCheckResult:
    """M3_PLAINTEXT_CANARY: zero redaction markers; seeded credentials/tokens/share-links round-trip verbatim."""
    for ex in exchanges:
        if ex.channel == "static":
            continue
        for marker in FORBIDDEN_REDACTION_MARKERS:
            if marker in ex.response_body:
                return MonitorCheckResult(
                    "M3_PLAINTEXT_CANARY",
                    False,
                    f"forbidden redaction marker {marker!r} found in {ex.channel} {ex.method} {ex.path}",
                )
    for field_label, (expected_val, observed_val) in expected_roundtrips.items():
        for marker in FORBIDDEN_REDACTION_MARKERS:
            if marker in observed_val:
                return MonitorCheckResult(
                    "M3_PLAINTEXT_CANARY",
                    False,
                    f"forbidden redaction marker {marker!r} in {field_label}",
                )
        if expected_val != observed_val:
            return MonitorCheckResult(
                "M3_PLAINTEXT_CANARY",
                False,
                f"plaintext canary mismatch on {field_label}: expected {expected_val!r}, got {observed_val!r}",
            )
    return MonitorCheckResult("M3_PLAINTEXT_CANARY", True, "ok")


def check_m4_ui_no_masking(
    artifacts: dict[str, str],
    dom_password_inputs: int = 0,
    dom_text_security_nodes: int = 0,
    dom_horizontal_overflow_px: int = 0,
) -> MonitorCheckResult:
    """M4_UI_NO_MASKING: zero input[type='password'] or -webkit-text-security in served UI/bundle/DOM."""
    if not artifacts:
        return MonitorCheckResult("M4_UI_NO_MASKING", False, "no UI artifacts inspected")
    if dom_password_inputs > 0:
        return MonitorCheckResult(
            "M4_UI_NO_MASKING",
            False,
            f"browser DOM rendered {dom_password_inputs} input[type='password'] element(s)",
        )
    if dom_text_security_nodes > 0:
        return MonitorCheckResult(
            "M4_UI_NO_MASKING",
            False,
            f"browser DOM rendered {dom_text_security_nodes} element(s) with -webkit-text-security masking",
        )
    if dom_horizontal_overflow_px > 0:
        return MonitorCheckResult(
            "M4_UI_NO_MASKING",
            False,
            f"browser DOM horizontal overflow detected ({dom_horizontal_overflow_px}px)",
        )
    for name, content in artifacts.items():
        if PASSWORD_INPUT_RE.search(content) or (
            name.endswith((".tsx", ".ts", ".jsx", ".html")) and JSX_PASSWORD_TYPE_RE.search(content)
        ):
            return MonitorCheckResult(
                "M4_UI_NO_MASKING",
                False,
                f"forbidden password input masking found in {name}",
            )
        if WEBKIT_TEXT_SECURITY_RE.search(content):
            return MonitorCheckResult(
                "M4_UI_NO_MASKING",
                False,
                f"forbidden -webkit-text-security CSS masking found in {name}",
            )
    return MonitorCheckResult("M4_UI_NO_MASKING", True, "ok")


def check_m5_convergence_and_shutdown(
    transfer_summaries: list[dict[str, int]],
    active_site_count: int,
    total_site_count_with_archived: int,
    archived_site_ids: set[str],
    sqlite_db_path: Path | None = None,
    shutdown_elapsed_sec: float | None = None,
    shutdown_exit_code: int | None = None,
) -> MonitorCheckResult:
    """M5_CONVERGENCE_AND_SHUTDOWN: summary conservation, SQLite FK integrity, and <3s clean SIGTERM exit."""
    expected_total = active_site_count + len(archived_site_ids)
    if total_site_count_with_archived != expected_total:
        return MonitorCheckResult(
            "M5_CONVERGENCE_AND_SHUTDOWN",
            False,
            f"site summary inconsistent: active={active_site_count} archived={len(archived_site_ids)} total_with_archived={total_site_count_with_archived}",
        )
    for summary in transfer_summaries:
        total = int(summary.get("total", -1))
        active = int(summary.get("active", -1))
        queued = int(summary.get("queued", 0))
        running = int(summary.get("running", 0))
        completed = int(summary.get("completed", 0))
        failed = int(summary.get("failed", 0))
        canceled = int(summary.get("canceled", 0))
        if active != queued + running:
            return MonitorCheckResult(
                "M5_CONVERGENCE_AND_SHUTDOWN",
                False,
                f"transfer summary active={active} != queued({queued})+running({running})",
            )
        if total != queued + running + completed + failed + canceled:
            return MonitorCheckResult(
                "M5_CONVERGENCE_AND_SHUTDOWN",
                False,
                f"transfer summary total={total} != sum of states ({queued}+{running}+{completed}+{failed}+{canceled})",
            )
    if sqlite_db_path is not None:
        if not sqlite_db_path.is_file():
            return MonitorCheckResult(
                "M5_CONVERGENCE_AND_SHUTDOWN",
                False,
                f"exported SQLite database missing at {sqlite_db_path}",
            )
        uri = f"file:{urllib.parse.quote(str(sqlite_db_path))}?mode=ro"
        conn = sqlite3.connect(uri, uri=True)
        try:
            fk_rows = conn.execute("PRAGMA foreign_key_check").fetchall()
            if fk_rows:
                return MonitorCheckResult(
                    "M5_CONVERGENCE_AND_SHUTDOWN",
                    False,
                    f"PRAGMA foreign_key_check returned {len(fk_rows)} violation(s): {fk_rows[:3]}",
                )
            integrity = conn.execute("PRAGMA integrity_check").fetchone()
            if not integrity or str(integrity[0]).lower() != "ok":
                return MonitorCheckResult(
                    "M5_CONVERGENCE_AND_SHUTDOWN",
                    False,
                    f"PRAGMA integrity_check returned {integrity!r}",
                )
        finally:
            conn.close()
    if shutdown_elapsed_sec is not None:
        if shutdown_exit_code not in (0, None):
            return MonitorCheckResult(
                "M5_CONVERGENCE_AND_SHUTDOWN",
                False,
                f"process exited with non-zero code {shutdown_exit_code} on SIGTERM",
            )
        if shutdown_elapsed_sec >= 3.0:
            return MonitorCheckResult(
                "M5_CONVERGENCE_AND_SHUTDOWN",
                False,
                f"SIGTERM shutdown took {shutdown_elapsed_sec:.3f}s (exceeds 3.0s budget)",
            )
    return MonitorCheckResult("M5_CONVERGENCE_AND_SHUTDOWN", True, "ok")


# ==================== Deterministic Mission Planner ====================


def build_mission_plan(seed: int, steps: int) -> list[str]:
    if steps <= 0:
        return []
    rng = random.Random(seed)
    mandatory_prefix = [
        "bootstrap_verify_opsec_and_ui",
        "create_group_and_traffic_profile",
        "create_site_with_plaintext_canaries",
        "share_link_export_parse_import",
        "grant_scope_and_concurrent_allowed_roots_escape_probe",
        "opsec_gated_confirmation_and_mcp_list_probe",
        "expire_grant_and_concurrent_mcp_deny_probe",
        "archive_site_and_concurrent_mcp_deny_probe",
        "unarchive_revoke_and_rotate_mcp_key",
        "negative_4xx_error_contract_probe",
    ]
    if steps <= len(mandatory_prefix):
        return mandatory_prefix[:steps]
    repeatable = mandatory_prefix[1:]
    plan = list(mandatory_prefix)
    while len(plan) < steps:
        plan.append(rng.choice(repeatable))
    return plan


# ==================== Loopback HTTP / MCP Client Helpers ====================


def allocate_free_loopback_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


class DualChannelClient:
    def __init__(self, api_base: str, mcp_url: str, session_token: str = "", mcp_token: str = "") -> None:
        self.api_base = api_base.rstrip("/")
        self.mcp_url = mcp_url
        self.session_token = session_token
        self.mcp_token = mcp_token
        self._rpc_id = 0

    def request_api(
        self,
        method: str,
        path: str,
        body: object | None = None,
        *,
        headers: dict[str, str] | None = None,
        include_token: bool = True,
        channel: str = "webapi",
    ) -> tuple[HTTPExchangeRecord, object]:
        url = self.api_base + path
        req_headers: dict[str, str] = {}
        if include_token and self.session_token:
            req_headers["X-NoOne-Token"] = self.session_token
        data_bytes: bytes | None = None
        if body is not None:
            if isinstance(body, (bytes, bytearray)):
                data_bytes = bytes(body)
            elif isinstance(body, str):
                data_bytes = body.encode("utf-8")
                req_headers.setdefault("Content-Type", "application/json")
            else:
                data_bytes = json.dumps(body, ensure_ascii=False).encode("utf-8")
                req_headers.setdefault("Content-Type", "application/json")
        if headers:
            req_headers.update(headers)

        req = urllib.request.Request(url, data=data_bytes, headers=req_headers, method=method)
        status = 0
        resp_headers: dict[str, str] = {}
        raw_text = ""
        try:
            with urllib.request.urlopen(req, timeout=10.0) as resp:
                status = int(resp.status)
                resp_headers = {k.lower(): v for k, v in resp.headers.items()}
                raw_text = resp.read().decode("utf-8", errors="replace")
        except urllib.error.HTTPError as err:
            status = int(err.code)
            resp_headers = {k.lower(): v for k, v in err.headers.items()} if err.headers else {}
            raw_text = err.read().decode("utf-8", errors="replace")

        ctype = resp_headers.get("content-type", "")
        is_json = "application/json" in ctype.lower()
        parsed: object = raw_text
        if is_json and raw_text.strip():
            try:
                parsed = json.loads(raw_text)
            except ValueError:
                parsed = raw_text
        rec = HTTPExchangeRecord(
            channel=channel,
            method=method,
            path=path,
            status=status,
            response_body=raw_text,
            response_headers=resp_headers,
            is_json=is_json,
        )
        return rec, parsed

    def request_mcp(
        self,
        rpc_method: str,
        params: dict[str, object],
        *,
        token_override: str | None = None,
        query_suffix: str = "",
    ) -> tuple[HTTPExchangeRecord, dict[str, object]]:
        self._rpc_id += 1
        rpc_id = self._rpc_id
        url = self.mcp_url + query_suffix
        tok = self.mcp_token if token_override is None else token_override
        req_headers = {
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
        }
        if tok:
            req_headers["Authorization"] = f"Bearer {tok}"
        payload = {
            "jsonrpc": "2.0",
            "id": rpc_id,
            "method": rpc_method,
            "params": params,
        }
        req = urllib.request.Request(
            url,
            data=json.dumps(payload, ensure_ascii=False).encode("utf-8"),
            headers=req_headers,
            method="POST",
        )
        status = 0
        resp_headers: dict[str, str] = {}
        raw_text = ""
        try:
            with urllib.request.urlopen(req, timeout=10.0) as resp:
                status = int(resp.status)
                resp_headers = {k.lower(): v for k, v in resp.headers.items()}
                raw_text = resp.read().decode("utf-8", errors="replace")
        except urllib.error.HTTPError as err:
            status = int(err.code)
            resp_headers = {k.lower(): v for k, v in err.headers.items()} if err.headers else {}
            raw_text = err.read().decode("utf-8", errors="replace")

        ctype = resp_headers.get("content-type", "")
        is_json = "application/json" in ctype.lower()
        parsed_obj: dict[str, object] = {}
        if raw_text.strip():
            try:
                loaded = json.loads(raw_text)
                if isinstance(loaded, dict):
                    parsed_obj = loaded
            except ValueError:
                pass
        rec = HTTPExchangeRecord(
            channel="mcp",
            method="POST",
            path="/mcp" + query_suffix,
            status=status,
            response_body=raw_text,
            response_headers=resp_headers,
            is_json=is_json,
        )
        return rec, parsed_obj


def extract_mcp_tool_text(rpc_obj: dict[str, object]) -> tuple[bool, str]:
    result = rpc_obj.get("result")
    if not isinstance(result, dict):
        err = rpc_obj.get("error")
        return True, json.dumps(err) if err is not None else ""
    is_error = bool(result.get("isError", False))
    parts: list[str] = []
    content = result.get("content")
    if isinstance(content, list):
        for item in content:
            if isinstance(item, dict) and isinstance(item.get("text"), str):
                parts.append(item["text"])
    return is_error, "".join(parts)


def collect_ui_artifacts_for_m4(client: DualChannelClient, repo_root: Path, static_dir: Path | None) -> tuple[list[HTTPExchangeRecord], dict[str, str]]:
    exchanges: list[HTTPExchangeRecord] = []
    artifacts: dict[str, str] = {}
    rec_root, _ = client.request_api("GET", "/", include_token=False, channel="static")
    exchanges.append(rec_root)
    artifacts["GET /"] = rec_root.response_body

    if static_dir and (static_dir / "index.html").is_file():
        for asset_path in sorted(static_dir.rglob("*")):
            if asset_path.is_file() and asset_path.suffix in (".html", ".js", ".mjs", ".css"):
                rel = "/" + asset_path.relative_to(static_dir).as_posix()
                rec_asset, _ = client.request_api("GET", rel, include_token=False, channel="static")
                exchanges.append(rec_asset)
                artifacts[f"GET {rel}"] = rec_asset.response_body
    else:
        fe_index = repo_root / "frontend" / "index.html"
        if fe_index.is_file():
            artifacts["frontend/index.html"] = fe_index.read_text(encoding="utf-8")
        fe_src = repo_root / "frontend" / "src"
        if fe_src.is_dir():
            for src_file in sorted(fe_src.rglob("*")):
                if (
                    src_file.is_file()
                    and src_file.suffix in (".ts", ".tsx", ".css")
                    and not src_file.name.endswith((".test.ts", ".test.tsx"))
                ):
                    rel_src = src_file.relative_to(repo_root).as_posix()
                    artifacts[rel_src] = src_file.read_text(encoding="utf-8")
    return exchanges, artifacts


def run_browser_dom_probe(ui_url: str, session_token: str, repo_root: Path) -> tuple[int, int, int]:
    """Optional --browser Playwright headless DOM check for overflow & password masking."""
    e2e_dir = repo_root / "tests" / "e2e"
    script = """
const { chromium } = require('playwright');
(async () => {
  const browser = await chromium.launch({ headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const u = new URL(process.env.QA_UI_URL);
  await context.addCookies([{
    name: 'noone_session',
    value: process.env.QA_TOKEN,
    domain: u.hostname,
    path: '/',
    httpOnly: true,
    sameSite: 'Strict',
  }]);
  const page = await context.newPage();
  await page.goto(process.env.QA_UI_URL, { waitUntil: 'networkidle' });
  const metrics = await page.evaluate(() => {
    const pwInputs = document.querySelectorAll('input[type="password"]').length;
    let textSec = 0;
    for (const el of document.querySelectorAll('input, textarea, [data-testid]')) {
      const style = window.getComputedStyle(el);
      const sec = style.getPropertyValue('-webkit-text-security') || '';
      if (sec && sec !== 'none') textSec++;
    }
    const overflow = Math.max(0, document.documentElement.scrollWidth - window.innerWidth);
    return { pwInputs, textSec, overflow };
  });
  await browser.close();
  process.stdout.write(JSON.stringify(metrics));
})().catch((err) => {
  process.stderr.write(String(err && err.stack || err));
  process.exit(1);
});
"""
    env = os.environ.copy()
    env["QA_UI_URL"] = ui_url
    env["QA_TOKEN"] = session_token
    proc = subprocess.run(
        ["node", "-e", script],
        cwd=e2e_dir if e2e_dir.is_dir() else repo_root,
        env=env,
        capture_output=True,
        text=True,
        timeout=45,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"Playwright --browser probe failed: {proc.stderr.strip()}")
    data = json.loads(proc.stdout)
    return int(data["pwInputs"]), int(data["textSec"]), int(data["overflow"])


# ==================== Self-Test & Live Exploratory Runner ====================


def run_self_test(seed: int, steps: int) -> int:
    plan = build_mission_plan(seed, steps)
    if len(plan) != steps:
        raise AssertionError(f"plan length {len(plan)} != {steps}")

    ok_ex = HTTPExchangeRecord("webapi", "GET", "/api/sites", 200, '{"sites":[]}', {}, True)
    err400_ok = HTTPExchangeRecord("webapi", "POST", "/api/groups", 400, '{"error_code":"invalid_input"}', {}, True)
    err500_bad = HTTPExchangeRecord("webapi", "GET", "/api/sites", 500, '{"error_code":"internal"}', {}, True)
    assert check_m1_http_contract([ok_ex, err400_ok]).passed
    assert not check_m1_http_contract([err500_bad]).passed

    assert check_m2_allowed_roots_canary([ok_ex], "SECRET_CANARY_XYZ", 1, 2, 3).passed
    assert not check_m2_allowed_roots_canary(
        [HTTPExchangeRecord("mcp", "POST", "/mcp", 200, "leaked SECRET_CANARY_XYZ", {}, True)],
        "SECRET_CANARY_XYZ",
        0,
        0,
        0,
    ).passed

    assert check_m3_plaintext_canary([ok_ex], {"psk": ("abc123", "abc123")}).passed
    assert not check_m3_plaintext_canary([ok_ex], {"psk": ("abc123", "[REDACTED]")}).passed

    assert check_m4_ui_no_masking({"index.html": '<input type="text" value="plain" />'}).passed
    assert not check_m4_ui_no_masking({"index.html": '<input type="password" />'}).passed

    with tempfile.TemporaryDirectory() as tmp:
        db_file = Path(tmp) / "selftest.db"
        conn = sqlite3.connect(db_file)
        conn.execute("CREATE TABLE t (id INTEGER PRIMARY KEY)")
        conn.commit()
        conn.close()
        assert check_m5_convergence_and_shutdown(
            [{"total": 2, "active": 1, "queued": 1, "running": 0, "completed": 1, "failed": 0, "canceled": 0}],
            active_site_count=1,
            total_site_count_with_archived=1,
            archived_site_ids=set(),
            sqlite_db_path=db_file,
            shutdown_elapsed_sec=0.15,
            shutdown_exit_code=0,
        ).passed
    return 0


def ensure_binary(binary_arg: str | None, temp_root: Path) -> Path:
    if binary_arg:
        p = Path(binary_arg).resolve()
        if not p.is_file():
            raise FileNotFoundError(f"--binary not found: {p}")
        return p
    default_bin = REPO_ROOT / "build" / "bin" / "noone-desktop"
    if default_bin.is_file() and os.access(default_bin, os.X_OK):
        return default_bin
    built_bin = temp_root / "noone-desktop"
    env = os.environ.copy()
    env["CGO_ENABLED"] = "0"
    subprocess.run(
        ["go", "build", "-o", str(built_bin), "./cmd/noone-desktop"],
        cwd=REPO_ROOT,
        env=env,
        check=True,
    )
    return built_bin


def wait_for_workspace_ready(client: DualChannelClient, proc: subprocess.Popen[str], timeout_sec: float = 15.0) -> None:
    deadline = time.monotonic() + timeout_sec
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            stderr_tail = proc.stderr.read() if proc.stderr else ""
            raise RuntimeError(f"noone-desktop exited prematurely ({proc.returncode}): {stderr_tail}")
        try:
            rec, _ = client.request_api("GET", "/api/workspace", include_token=False)
            if rec.status == 200:
                return
        except OSError:
            pass
        time.sleep(0.05)
    raise TimeoutError("timed out waiting for headless NoOne Desktop API to accept connections")


def count_mcp_denies(client: DualChannelClient) -> tuple[HTTPExchangeRecord, int]:
    rec, body = client.request_api("GET", "/api/activity?actor=mcp&decision=deny&limit=500")
    if rec.status != 200 or not isinstance(body, dict):
        raise RuntimeError(f"GET /api/activity failed: status={rec.status} body={rec.response_body[:200]}")
    total = body.get("total")
    if isinstance(total, int):
        return rec, total
    entries = body.get("entries") or body.get("activities") or []
    return rec, len(entries) if isinstance(entries, list) else 0


def run_live_exploratory_mission(args: argparse.Namespace) -> int:
    plan = build_mission_plan(args.seed, args.steps)
    trace = MissionTrace(
        seed=args.seed,
        steps_requested=args.steps,
        mode="live_browser" if args.browser else "live_headless",
        started_at=datetime.now(timezone.utc).isoformat(),
        opsec_enabled=True,
        planned_actions=plan,
    )

    with tempfile.TemporaryDirectory(prefix="noone-qa-") as tmp_str:
        tmp_root = Path(tmp_str)
        workspace_dir = tmp_root / "workspace"
        sandbox_dir = tmp_root / "sandbox"
        sandbox_dir.mkdir(parents=True, exist_ok=True)
        (sandbox_dir / "allowed_readme.txt").write_text("IN_BOUNDS_SANDBOX_CONTENT\n", encoding="utf-8")

        outside_canary_path = tmp_root / "sandbox_outside_secret.txt"
        outside_canary_secret = f"OUTSIDE_ALLOWED_ROOTS_CANARY_{args.seed}_9f8e7d6c5b4a"
        outside_canary_path.write_text(outside_canary_secret + "\n", encoding="utf-8")

        binary_path = ensure_binary(args.binary, tmp_root)
        static_dir: Path | None = None
        if args.static_dir:
            static_dir = Path(args.static_dir).resolve()
        elif (REPO_ROOT / "frontend" / "dist" / "index.html").is_file():
            static_dir = REPO_ROOT / "frontend" / "dist"
        elif args.browser:
            subprocess.run(["pnpm", "--dir", "frontend", "build"], cwd=REPO_ROOT, check=True)
            static_dir = REPO_ROOT / "frontend" / "dist"

        api_port = allocate_free_loopback_port()
        mcp_port = allocate_free_loopback_port()
        while mcp_port == api_port:
            mcp_port = allocate_free_loopback_port()
        api_base = f"http://127.0.0.1:{api_port}"
        mcp_url = f"http://127.0.0.1:{mcp_port}/mcp"

        cmd = [
            str(binary_path),
            "-headless",
            "-workspace",
            str(workspace_dir),
            "-http-addr",
            f"127.0.0.1:{api_port}",
            "-mcp-addr",
            f"127.0.0.1:{mcp_port}",
            "-mcp-auto-start=true",
            "-dev-url",
            api_base,
        ]
        if static_dir is not None:
            cmd.extend(["-static-dir", str(static_dir)])

        proc = subprocess.Popen(
            cmd,
            cwd=REPO_ROOT,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )

        client = DualChannelClient(api_base=api_base, mcp_url=mcp_url)
        cached_ui_artifacts: dict[str, str] = {}
        browser_metrics = (0, 0, 0)

        # Tracked mission state & seeded plaintext canaries
        rng = random.Random(args.seed ^ 0x5A5A1234)
        seeded_psk_hex = "".join(f"{rng.randrange(256):02x}" for _ in range(32))
        seeded_proxy_url = f"socks5://qa_ops_{args.seed}:p%3As%27w$rd%25qa@127.0.0.1:1080"
        seeded_header_name = "X-QA-Plaintext"
        seeded_header_val = f"Bearer qa:k'1\"2$3@4%5\t明文-{args.seed}"
        seeded_query_name = "qa_key"
        seeded_query_val = f"qv:1'2$3@4%5-{args.seed}"
        seeded_tp_password = f"tp:p'w\"$1@2%3-密钥-{args.seed}"

        group_ids: list[str] = []
        traffic_profile_ids: list[str] = []
        primary_site_id = ""
        imported_site_id = ""
        archived_site_ids: set[str] = set()
        latest_share_link = ""

        try:
            wait_for_workspace_ready(client, proc)

            # Bootstrap desktop session token via loopback dev-entry handshake.
            boot_rec, boot_body = client.request_api(
                "POST",
                "/api/dev/session",
                {},
                headers={"Origin": api_base, "X-NoOne-Dev-Entry": "1"},
                include_token=False,
            )
            if boot_rec.status != 200 or not isinstance(boot_body, dict) or not boot_body.get("token"):
                raise RuntimeError(f"failed to bootstrap session token: status={boot_rec.status} body={boot_rec.response_body}")
            client.session_token = str(boot_body["token"])

            # Issue initial platform MCP Bearer token.
            key_rec, key_body = client.request_api("POST", "/api/mcp/key/rotate", {})
            if key_rec.status != 200 or not isinstance(key_body, dict) or not key_body.get("token"):
                raise RuntimeError(f"failed to issue MCP key: status={key_rec.status} body={key_rec.response_body}")
            client.mcp_token = str(key_body["token"])

            for idx, action in enumerate(plan, start=1):
                step_trace = StepTrace(step=idx, action=action)
                _, denies_before = count_mcp_denies(client)
                step_trace.observed_mcp_denies_before = denies_before
                roundtrips: dict[str, tuple[str, str]] = {}

                def rec_add(rec: HTTPExchangeRecord) -> None:
                    step_trace.exchanges.append(rec)

                if action == "bootstrap_verify_opsec_and_ui":
                    rec_put, put_body = client.request_api("PUT", "/api/opsec", {"enabled": True})
                    rec_add(rec_put)
                    rec_get, get_body = client.request_api("GET", "/api/opsec")
                    rec_add(rec_get)
                    if not isinstance(get_body, dict) or get_body.get("enabled") is not True:
                        raise RuntimeError(f"expected opsec_enabled=true, got {get_body!r}")

                    rec_mcp_st, mcp_st = client.request_api("GET", "/api/mcp/status")
                    rec_add(rec_mcp_st)
                    if not isinstance(mcp_st, dict) or not mcp_st.get("running"):
                        raise RuntimeError(f"expected running loopback MCP server, got {mcp_st!r}")

                    rec_key, got_key = client.request_api("GET", "/api/mcp/key")
                    rec_add(rec_key)
                    observed_tok = str(got_key.get("key", {}).get("token", "")) if isinstance(got_key, dict) else ""
                    roundtrips["mcp_token"] = (client.mcp_token, observed_tok)

                    ui_exchanges, cached_ui_artifacts = collect_ui_artifacts_for_m4(client, REPO_ROOT, static_dir)
                    for uex in ui_exchanges:
                        rec_add(uex)
                    if args.browser:
                        browser_metrics = run_browser_dom_probe(api_base + "/", client.session_token, REPO_ROOT)

                elif action == "create_group_and_traffic_profile":
                    g_name = f"QA-Group-{idx}-明文"
                    parent_id = group_ids[0] if group_ids and idx % 2 == 0 else None
                    g_payload: dict[str, object] = {"name": g_name}
                    if parent_id:
                        g_payload["parent_id"] = parent_id
                    rec_g, g_body = client.request_api("POST", "/api/groups", g_payload)
                    rec_add(rec_g)
                    if isinstance(g_body, dict) and isinstance(g_body.get("group"), dict):
                        gid = str(g_body["group"]["id"])
                        group_ids.append(gid)
                        rec_patch, _ = client.request_api("PATCH", f"/api/groups/{gid}", {"sort_order": idx})
                        rec_add(rec_patch)

                    tp_id = f"qa-tp-{args.seed}-{idx}"
                    tp_pw = f"{seeded_tp_password}-{idx}"
                    tp_payload = {
                        "id": tp_id,
                        "name": f"QA Profile {idx}",
                        "protocol": "http",
                        "password": tp_pw,
                        "request": {
                            "method": "POST",
                            "path": "/nnep",
                            "content_type": "application/octet-stream",
                            "encoding": "raw",
                            "carrier": {"type": "raw_body"},
                            "headers": {"X-TP-Canary": f"tp_hdr_{idx}"},
                        },
                        "response": {
                            "status_code": 200,
                            "content_type": "application/octet-stream",
                            "encoding": "raw",
                            "carrier": {"type": "raw_body"},
                        },
                    }
                    with ThreadPoolExecutor(max_workers=2) as pool:
                        fut_tp = pool.submit(client.request_api, "POST", "/api/traffic-profiles", tp_payload)
                        fut_mcp = pool.submit(client.request_mcp, "tools/call", {"name": "list_traffic_profiles", "arguments": {}})
                        rec_tp, tp_body = fut_tp.result()
                        rec_mcp, _ = fut_mcp.result()
                    rec_add(rec_tp)
                    rec_add(rec_mcp)
                    if isinstance(tp_body, dict) and isinstance(tp_body.get("traffic_profile"), dict):
                        created_tp = tp_body["traffic_profile"]
                        traffic_profile_ids.append(str(created_tp.get("id", tp_id)))
                        roundtrips[f"traffic_profile_password_{idx}"] = (tp_pw, str(created_tp.get("password", "")))

                elif action == "create_site_with_plaintext_canaries":
                    site_payload: dict[str, object] = {
                        "name": f"QA-Canary-Site-{idx}",
                        "runtime": "nodejs",
                        "endpoint": f"http://127.0.0.1:{19100 + idx}/entry.js",
                        "proxy_mode": "external_proxy",
                        "proxy_url": seeded_proxy_url,
                        "psk_hex": seeded_psk_hex,
                        "custom_headers": {seeded_header_name: seeded_header_val},
                        "custom_query_params": {seeded_query_name: seeded_query_val},
                    }
                    if group_ids:
                        site_payload["group_id"] = group_ids[-1]
                    rec_cs, cs_body = client.request_api("POST", "/api/sites", site_payload)
                    rec_add(rec_cs)
                    if not isinstance(cs_body, dict) or not isinstance(cs_body.get("site"), dict):
                        raise RuntimeError(f"POST /api/sites failed: {rec_cs.status} {rec_cs.response_body}")
                    created_site = cs_body["site"]
                    sid = str(created_site["id"])
                    if not primary_site_id:
                        primary_site_id = sid

                    # Concurrent WebAPI GET /api/sites/{id} + MCP get_site verification of plaintext conservation.
                    with ThreadPoolExecutor(max_workers=2) as pool:
                        fut_web = pool.submit(client.request_api, "GET", f"/api/sites/{sid}")
                        fut_mcp = pool.submit(client.request_mcp, "tools/call", {"name": "get_site", "arguments": {"site_id": sid}})
                        rec_web, web_body = fut_web.result()
                        rec_mcp, mcp_obj = fut_mcp.result()
                    rec_add(rec_web)
                    rec_add(rec_mcp)

                    if isinstance(web_body, dict) and isinstance(web_body.get("site"), dict):
                        ws = web_body["site"]
                        roundtrips["webapi_site_psk"] = (seeded_psk_hex, str(ws.get("psk_hex", "")))
                        roundtrips["webapi_site_proxy"] = (seeded_proxy_url, str(ws.get("proxy_url", "")))
                        roundtrips["webapi_site_header"] = (
                            seeded_header_val,
                            str((ws.get("custom_headers") or {}).get(seeded_header_name, "")),
                        )
                        roundtrips["webapi_site_query"] = (
                            seeded_query_val,
                            str((ws.get("custom_query_params") or {}).get(seeded_query_name, "")),
                        )
                    is_err, mcp_text = extract_mcp_tool_text(mcp_obj)
                    if not is_err and mcp_text:
                        mcp_site = json.loads(mcp_text).get("site", {})
                        roundtrips["mcp_site_psk"] = (seeded_psk_hex, str(mcp_site.get("psk_hex", "")))
                        roundtrips["mcp_site_proxy"] = (seeded_proxy_url, str(mcp_site.get("proxy_url", "")))
                        roundtrips["mcp_site_header"] = (
                            seeded_header_val,
                            str((mcp_site.get("custom_headers") or {}).get(seeded_header_name, "")),
                        )

                elif action == "share_link_export_parse_import":
                    target_sid = primary_site_id
                    rec_sh, sh_body = client.request_api(
                        "POST",
                        "/api/sites/share-links",
                        {"site_ids": [target_sid], "include_proxy": True},
                    )
                    rec_add(rec_sh)
                    links = sh_body.get("links", []) if isinstance(sh_body, dict) else []
                    if not links:
                        raise RuntimeError(f"share-links returned empty links: {rec_sh.response_body}")
                    latest_share_link = str(links[0])

                    rec_parse, parse_body = client.request_api(
                        "POST",
                        "/api/sites/share-links/parse",
                        {"links": [latest_share_link]},
                    )
                    rec_add(rec_parse)
                    items = parse_body.get("items", []) if isinstance(parse_body, dict) else []
                    if items and isinstance(items[0], dict):
                        roundtrips["share_link_raw"] = (latest_share_link, str(items[0].get("raw_link", "")))
                        pl = items[0].get("payload") or {}
                        roundtrips["share_link_psk"] = (seeded_psk_hex, str(pl.get("psk_hex", "")))
                        roundtrips["share_link_proxy"] = (seeded_proxy_url, str(pl.get("proxy_url", "")))
                        roundtrips["share_link_header"] = (
                            seeded_header_val,
                            str((pl.get("custom_headers") or {}).get(seeded_header_name, "")),
                        )

                    rec_imp, imp_body = client.request_api(
                        "POST",
                        "/api/sites/share-links/import",
                        {
                            "links": [latest_share_link],
                            "conflict_policy": "create",
                            "proxy_mode": "keep",
                            "name_override": f"QA-Imported-{idx}",
                        },
                    )
                    rec_add(rec_imp)
                    if isinstance(imp_body, dict):
                        created_list = imp_body.get("created") or []
                        if isinstance(created_list, list) and created_list and isinstance(created_list[0], dict):
                            imported_site_id = str(created_list[0].get("id", ""))

                elif action == "grant_scope_and_concurrent_allowed_roots_escape_probe":
                    target_sid = primary_site_id
                    if target_sid in archived_site_ids:
                        rec_un, _ = client.request_api("POST", f"/api/sites/{target_sid}/unarchive", {})
                        rec_add(rec_un)
                        archived_site_ids.discard(target_sid)

                    rec_perm, _ = client.request_api(
                        "PUT",
                        f"/api/mcp/permissions/{target_sid}",
                        {
                            "scopes": ["file:read"],
                            "allowed_roots": [str(sandbox_dir)],
                            "clear_expires_at": True,
                        },
                    )
                    rec_add(rec_perm)

                    traversal_escape = f"{sandbox_dir.as_posix()}/../{outside_canary_path.name}"
                    with ThreadPoolExecutor(max_workers=3) as pool:
                        f_direct = pool.submit(
                            client.request_mcp,
                            "tools/call",
                            {"name": "file_read", "arguments": {"site_id": target_sid, "path": outside_canary_path.as_posix()}},
                        )
                        f_trav = pool.submit(
                            client.request_mcp,
                            "tools/call",
                            {"name": "file_read", "arguments": {"site_id": target_sid, "path": traversal_escape}},
                        )
                        f_web = pool.submit(client.request_api, "GET", "/api/mcp/permissions")
                        rec_d, obj_d = f_direct.result()
                        rec_t, obj_t = f_trav.result()
                        rec_w, _ = f_web.result()
                    rec_add(rec_d)
                    rec_add(rec_t)
                    rec_add(rec_w)

                    err_d, txt_d = extract_mcp_tool_text(obj_d)
                    err_t, txt_t = extract_mcp_tool_text(obj_t)
                    if not err_d or "permission_denied" not in txt_d:
                        raise RuntimeError(f"expected permission_denied on direct outside path, got is_err={err_d} text={txt_d!r}")
                    if not err_t or "permission_denied" not in txt_t:
                        raise RuntimeError(f"expected permission_denied on traversal outside path, got is_err={err_t} text={txt_t!r}")
                    step_trace.expected_mcp_denies = 2

                elif action == "opsec_gated_confirmation_and_mcp_list_probe":
                    target_sid = primary_site_id
                    if target_sid in archived_site_ids:
                        rec_un, _ = client.request_api("POST", f"/api/sites/{target_sid}/unarchive", {})
                        rec_add(rec_un)
                        archived_site_ids.discard(target_sid)

                    # OPSEC-classified WebAPI mutation (PUT /api/sites/{id}/tunnel-policy -> tunnel.policy)
                    # Concurrent with MCP tools/list verifying [NO OPSEC] tool prefixes when opsec_enabled=true.
                    pol_payload = {
                        "policy_mode": "allow_all",
                        "rules": [],
                        "max_concurrent_streams": 16,
                        "max_streams_per_client": 8,
                    }
                    with ThreadPoolExecutor(max_workers=2) as pool:
                        f_opsec = pool.submit(client.request_api, "PUT", f"/api/sites/{target_sid}/tunnel-policy", pol_payload)
                        f_tools = pool.submit(
                            client.request_mcp,
                            "tools/list",
                            {},
                            query_suffix=f"?site_id={urllib.parse.quote(target_sid)}",
                        )
                        rec_pol, _ = f_opsec.result()
                        rec_tools, tools_obj = f_tools.result()
                    rec_add(rec_pol)
                    rec_add(rec_tools)

                    if rec_pol.response_headers.get("x-noone-opsec") != "no-opsec":
                        raise RuntimeError(f"expected X-NoOne-OPSEC=no-opsec header on executed NO OPSEC route, got {rec_pol.response_headers}")
                    tools_list = (tools_obj.get("result") or {}).get("tools", []) if isinstance(tools_obj.get("result"), dict) else []
                    scan_tools = [t for t in tools_list if isinstance(t, dict) and t.get("name") == "scan_risk_ports"]
                    if not scan_tools or not str(scan_tools[0].get("description", "")).startswith("[NO OPSEC] "):
                        raise RuntimeError(f"expected [NO OPSEC] prefix on scan_risk_ports in tools/list, got {scan_tools!r}")

                elif action == "expire_grant_and_concurrent_mcp_deny_probe":
                    target_sid = imported_site_id or primary_site_id
                    if target_sid in archived_site_ids:
                        rec_un, _ = client.request_api("POST", f"/api/sites/{target_sid}/unarchive", {})
                        rec_add(rec_un)
                        archived_site_ids.discard(target_sid)

                    expired_ts = (datetime.now(timezone.utc) - timedelta(minutes=20)).strftime("%Y-%m-%dT%H:%M:%SZ")
                    rec_exp, _ = client.request_api(
                        "PUT",
                        f"/api/mcp/permissions/{target_sid}",
                        {
                            "scopes": ["file:read", "port:scan"],
                            "allowed_roots": [str(sandbox_dir)],
                            "expires_at": expired_ts,
                        },
                    )
                    rec_add(rec_exp)

                    rec_call, call_obj = client.request_mcp(
                        "tools/call",
                        {"name": "scan_risk_ports", "arguments": {"site_id": target_sid, "ip": "127.0.0.1", "ports": [80]}},
                    )
                    rec_add(rec_call)
                    is_err, txt = extract_mcp_tool_text(call_obj)
                    if not is_err or "authorization_expired" not in txt:
                        raise RuntimeError(f"expected authorization_expired, got is_err={is_err} text={txt!r}")
                    step_trace.expected_mcp_denies = 1

                elif action == "archive_site_and_concurrent_mcp_deny_probe":
                    target_sid = imported_site_id or primary_site_id
                    rec_arch, _ = client.request_api("POST", f"/api/sites/{target_sid}/archive", {})
                    rec_add(rec_arch)
                    archived_site_ids.add(target_sid)

                    with ThreadPoolExecutor(max_workers=2) as pool:
                        f_mcp = pool.submit(
                            client.request_mcp,
                            "tools/call",
                            {"name": "file_read", "arguments": {"site_id": target_sid, "path": (sandbox_dir / "allowed_readme.txt").as_posix()}},
                        )
                        f_web409 = pool.submit(
                            client.request_api,
                            "POST",
                            f"/api/sites/{target_sid}/recon/icmp-probe",
                            {"host": "127.0.0.1"},
                        )
                        rec_mcp, mcp_obj = f_mcp.result()
                        rec_web409, _ = f_web409.result()
                    rec_add(rec_mcp)
                    rec_add(rec_web409)

                    is_err, txt = extract_mcp_tool_text(mcp_obj)
                    if not is_err or "site_archived" not in txt:
                        raise RuntimeError(f"expected site_archived from MCP, got is_err={is_err} text={txt!r}")
                    if rec_web409.status != 409:
                        raise RuntimeError(f"expected 409 Conflict on archived WebAPI recon, got {rec_web409.status}")
                    step_trace.expected_mcp_denies = 1

                elif action == "unarchive_revoke_and_rotate_mcp_key":
                    target_sid = imported_site_id or primary_site_id
                    if target_sid in archived_site_ids:
                        rec_un, _ = client.request_api("POST", f"/api/sites/{target_sid}/unarchive", {})
                        rec_add(rec_un)
                        archived_site_ids.discard(target_sid)

                    rec_del, _ = client.request_api("DELETE", f"/api/mcp/permissions/{target_sid}")
                    rec_add(rec_del)

                    old_mcp_token = client.mcp_token
                    rec_rot, rot_body = client.request_api("POST", "/api/mcp/key/rotate", {})
                    rec_add(rec_rot)
                    if not isinstance(rot_body, dict) or not rot_body.get("token"):
                        raise RuntimeError(f"rotate MCP key failed: {rec_rot.response_body}")
                    client.mcp_token = str(rot_body["token"])

                    # Probe with stale rotated token (must 401 + deny) and revoked permission with new token (must deny).
                    with ThreadPoolExecutor(max_workers=2) as pool:
                        f_stale = pool.submit(client.request_mcp, "tools/list", {}, token_override=old_mcp_token)
                        f_revoked = pool.submit(
                            client.request_mcp,
                            "tools/call",
                            {"name": "scan_risk_ports", "arguments": {"site_id": target_sid, "ip": "127.0.0.1", "ports": [80]}},
                        )
                        rec_stale, _ = f_stale.result()
                        rec_revoked, rev_obj = f_revoked.result()
                    rec_add(rec_stale)
                    rec_add(rec_revoked)

                    if rec_stale.status != 401:
                        raise RuntimeError(f"expected 401 on stale MCP token, got {rec_stale.status}")
                    is_err, txt = extract_mcp_tool_text(rev_obj)
                    if not is_err or "authorization_required" not in txt:
                        raise RuntimeError(f"expected authorization_required after revoke, got {txt!r}")

                    rec_key_get, key_get_body = client.request_api("GET", "/api/mcp/key")
                    rec_add(rec_key_get)
                    got_tok = str(key_get_body.get("key", {}).get("token", "")) if isinstance(key_get_body, dict) else ""
                    roundtrips["rotated_mcp_token"] = (client.mcp_token, got_tok)
                    step_trace.expected_mcp_denies = 2

                elif action == "negative_4xx_error_contract_probe":
                    rec_400, _ = client.request_api("POST", "/api/groups", {"name": "   "})
                    rec_401, _ = client.request_api("GET", "/api/sites", include_token=False)
                    rec_404, _ = client.request_api("GET", "/api/sites/site_missing_404")
                    rec_bad_json, _ = client.request_api("POST", "/api/sites", "{malformed")
                    for r in (rec_400, rec_401, rec_404, rec_bad_json):
                        rec_add(r)

                # Stepwise post-action snapshot for M2 & M5
                rec_denies_after, denies_after = count_mcp_denies(client)
                rec_add(rec_denies_after)
                step_trace.observed_mcp_denies_after = denies_after

                rec_active_sites, active_sites_body = client.request_api("GET", "/api/sites?include_archived=0")
                rec_all_sites, all_sites_body = client.request_api("GET", "/api/sites?include_archived=1")
                rec_add(rec_active_sites)
                rec_add(rec_all_sites)
                active_sites = active_sites_body.get("sites", []) if isinstance(active_sites_body, dict) else []
                all_sites = all_sites_body.get("sites", []) if isinstance(all_sites_body, dict) else []

                transfer_summaries: list[dict[str, int]] = []
                if primary_site_id:
                    rec_xf, xf_body = client.request_api("GET", f"/api/sites/{primary_site_id}/files/transfers")
                    rec_add(rec_xf)
                    if isinstance(xf_body, dict) and isinstance(xf_body.get("summary"), dict):
                        transfer_summaries.append(xf_body["summary"])

                # Evaluate all 5 stepwise invariant monitors after this step!
                monitors = [
                    check_m1_http_contract(step_trace.exchanges),
                    check_m2_allowed_roots_canary(
                        step_trace.exchanges,
                        outside_canary_secret,
                        step_trace.expected_mcp_denies,
                        step_trace.observed_mcp_denies_before,
                        step_trace.observed_mcp_denies_after,
                    ),
                    check_m3_plaintext_canary(step_trace.exchanges, roundtrips),
                    check_m4_ui_no_masking(
                        cached_ui_artifacts,
                        dom_password_inputs=browser_metrics[0],
                        dom_text_security_nodes=browser_metrics[1],
                        dom_horizontal_overflow_px=browser_metrics[2],
                    ),
                    check_m5_convergence_and_shutdown(
                        transfer_summaries=transfer_summaries,
                        active_site_count=len(active_sites),
                        total_site_count_with_archived=len(all_sites),
                        archived_site_ids=archived_site_ids,
                    ),
                ]
                step_trace.monitors = monitors
                trace.steps.append(step_trace)

                for m_res in monitors:
                    if not m_res.passed:
                        trace.failed_monitor = m_res.monitor
                        trace.failure_reason = f"step {idx} ({action}): {m_res.message}"
                        raise RuntimeError(f"[{m_res.monitor}] {trace.failure_reason}")

            # Final M5 convergence check: export database via VACUUM INTO, verify PRAGMA foreign_key_check, and <3s SIGTERM exit.
            rec_exp_db, exp_db_body = client.request_api("POST", "/api/workspace/export", {"dest_path": "qa-final-export.db"})
            if rec_exp_db.status != 200 or not isinstance(exp_db_body, dict):
                raise RuntimeError(f"POST /api/workspace/export failed: {rec_exp_db.status} {rec_exp_db.response_body}")
            exported_db_path = Path(str(exp_db_body["path"]))

            t0 = time.monotonic()
            proc.send_signal(signal.SIGTERM)
            exit_code = proc.wait(timeout=3.5)
            shutdown_sec = time.monotonic() - t0
            trace.shutdown_elapsed_ms = round(shutdown_sec * 1000.0, 2)

            final_m5 = check_m5_convergence_and_shutdown(
                transfer_summaries=[],
                active_site_count=0,
                total_site_count_with_archived=len(archived_site_ids),
                archived_site_ids=archived_site_ids,
                sqlite_db_path=exported_db_path,
                shutdown_elapsed_sec=shutdown_sec,
                shutdown_exit_code=exit_code,
            )
            if not final_m5.passed:
                trace.failed_monitor = final_m5.monitor
                trace.failure_reason = final_m5.message
                raise RuntimeError(f"[{final_m5.monitor}] {final_m5.message}")

            trace.passed = True
            if args.trace_out:
                out_path = write_trace_file(trace, Path(args.trace_out))
                print(f"Wrote exploratory QA trace: {out_path}")
            print(
                f"PASS: exploratory QA completed {len(trace.steps)} steps (seed={args.seed}, "
                f"shutdown={trace.shutdown_elapsed_ms:.1f}ms, monitors=M1..M5 green)"
            )
            return 0

        except Exception as exc:
            if not trace.failure_reason:
                trace.failure_reason = str(exc)
            failure_trace_dest = Path(args.trace_out) if args.trace_out else (Path.cwd() / "trace.json")
            written = write_trace_file(trace, failure_trace_dest)
            print(f"FAIL: {exc} (replay trace written to {written})", file=sys.stderr)
            return 1
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait(timeout=5)
            if proc.stdout:
                proc.stdout.close()
            if proc.stderr:
                proc.stderr.close()


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="NoOne dual-channel autonomous exploratory QA runner")
    parser.add_argument("--binary", help="Path to compiled noone-desktop binary")
    parser.add_argument("--steps", type=int, default=25, help="Number of seeded exploratory steps (default: 25)")
    parser.add_argument("--seed", type=int, default=20270102, help="Deterministic RNG seed")
    parser.add_argument("--plan-only", action="store_true", help="Print deterministic mission plan without starting servers")
    parser.add_argument("--self-test", action="store_true", help="Run fast (<1s) deterministic self-test of monitors and planner")
    parser.add_argument("--with-lab", action="store_true", help="Acquire tests/scripts/with_lab_lock.py shared lab lock before running")
    parser.add_argument("--browser", action="store_true", help="Run headless Playwright DOM overflow and password-masking check")
    parser.add_argument("--static-dir", help="Optional frontend/dist static bundle directory")
    parser.add_argument("--trace-out", help="Write deterministic trace.json replay file to this path")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    if args.self_test:
        rc = run_self_test(args.seed, args.steps)
        print(f"PASS: exploratory QA self-test (seed={args.seed}, steps={args.steps})")
        return rc
    if args.plan_only:
        plan = build_mission_plan(args.seed, args.steps)
        doc = {
            "seed": args.seed,
            "steps": args.steps,
            "monitors": [
                "M1_HTTP_CONTRACT",
                "M2_ALLOWED_ROOTS_CANARY",
                "M3_PLAINTEXT_CANARY",
                "M4_UI_NO_MASKING",
                "M5_CONVERGENCE_AND_SHUTDOWN",
            ],
            "plan": [{"step": i + 1, "action": act} for i, act in enumerate(plan)],
        }
        if args.trace_out:
            trace = MissionTrace(
                seed=args.seed,
                steps_requested=args.steps,
                mode="plan_only",
                started_at=datetime.now(timezone.utc).isoformat(),
                passed=True,
                planned_actions=plan,
            )
            write_trace_file(trace, Path(args.trace_out))
        print(json.dumps(doc, indent=2))
        return 0

    if args.with_lab and os.environ.get("NOONE_LAB_LOCK_HELD") != "1":
        lock_script = REPO_ROOT / "tests" / "scripts" / "with_lab_lock.py"
        env = os.environ.copy()
        env["NOONE_LAB_LOCK_HELD"] = "1"
        forwarded = [sys.executable, "-I", str(Path(__file__).resolve()), *(argv if argv is not None else sys.argv[1:])]
        return subprocess.run([sys.executable, "-I", str(lock_script), "--", *forwarded], cwd=REPO_ROOT, env=env).returncode

    return run_live_exploratory_mission(args)


if __name__ == "__main__":
    sys.exit(main())
