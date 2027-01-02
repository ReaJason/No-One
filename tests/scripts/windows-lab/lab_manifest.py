from __future__ import annotations

import dataclasses
import json
import os
import re
import tempfile
import urllib.parse
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[3]
STATE_DIR = REPO_ROOT / "build" / "windows-lab"
LOGS_DIR = STATE_DIR / "logs"
HOST_PUBLISH_DIR = STATE_DIR / "host" / "win-x64"
HOST_ZIP = STATE_DIR / "host-win-x64.zip"
MANIFEST_PATH = STATE_DIR / "manifest.json"
TIER0_MANIFEST_PATH = STATE_DIR / "tier0-manifest.json"
PROVISION_REPORT_PATH = STATE_DIR / "provision-report.json"
PREPARE_REPORT_PATH = STATE_DIR / "prepare-report.json"
KNOWN_HOSTS_PATH = STATE_DIR / "known_hosts"
SCRIPT_DIR = REPO_ROOT / "tests" / "scripts" / "windows-lab"
HOST_PROJECT = (
    REPO_ROOT / "tests" / "integration" / "testdata" / "windows_iis_host" / "NoOneIISPrivHost.csproj"
)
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

DOTNET_PUBLISH_TIMEOUT_SECONDS = 600
DEFAULT_GO_TEST_TIMEOUT_SECONDS = 2760
GO_TEST_TIMEOUT_GRACE_SECONDS = 60

_GO_DURATION_TOKEN = re.compile(r"(\d+(?:\.\d+)?)(ns|us|µs|μs|ms|s|m|h)")
_GO_DURATION_UNITS = {
    "ns": 1e-9,
    "us": 1e-6,
    "µs": 1e-6,
    "μs": 1e-6,
    "ms": 1e-3,
    "s": 1.0,
    "m": 60.0,
    "h": 3600.0,
}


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


def _split_env_pair(line: str) -> tuple[str, str] | None:
    if ":" not in line and "=" not in line:
        return None
    colon = line.find(":")
    equals = line.find("=")
    if colon < 0:
        separator = "="
    elif equals < 0:
        separator = ":"
    else:
        separator = ":" if colon < equals else "="
    key, value = line.split(separator, 1)
    return key.strip().lower(), value.strip()


def _parse_env_file(env_file: Path) -> tuple[list[str], str, str]:
    file_hosts: list[str] = []
    file_user = ""
    file_password = ""
    if not env_file.exists():
        return file_hosts, file_user, file_password
    for raw_line in env_file.read_text(encoding="utf-8-sig").splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#"):
            continue
        pair = _split_env_pair(line)
        if pair is None:
            file_hosts.extend(split_hosts(line))
            continue
        key, value = pair
        if key in ("host", "hosts"):
            file_hosts.extend(split_hosts(value))
        elif key in ("user", "username"):
            file_user = value
        elif key in ("password", "pass"):
            file_password = value
    return file_hosts, file_user, file_password


def load_config() -> LabConfig:
    env_file_value = os.environ.get("NOONE_WINDOWS_LAB_ENV_FILE")
    env_file = Path(env_file_value).expanduser() if env_file_value else REPO_ROOT / "tests" / "lab" / "local_win_env"
    file_hosts, file_user, file_password = _parse_env_file(env_file)

    env_hosts = split_hosts(os.environ.get("NOONE_WINDOWS_LAB_HOSTS", ""))
    hosts = env_hosts or file_hosts
    user = os.environ.get("NOONE_WINDOWS_LAB_USER", "").strip() or file_user
    password = os.environ.get("NOONE_WINDOWS_LAB_PASSWORD", "") or file_password
    if not hosts:
        raise LabError("no Windows lab hosts found; set NOONE_WINDOWS_LAB_HOSTS or populate tests/lab/local_win_env")
    if not user:
        raise LabError("Windows lab user is missing; set NOONE_WINDOWS_LAB_USER or populate tests/lab/local_win_env")
    if not password:
        raise LabError("Windows lab password is missing; set NOONE_WINDOWS_LAB_PASSWORD or populate tests/lab/local_win_env")
    return LabConfig(hosts=tuple(hosts), user=user, password=password)


def ps_quote(value: object) -> str:
    return "'" + str(value).replace("'", "''") + "'"


def remote_path(*parts: str) -> str:
    return "\\".join((REMOTE_ROOT, *parts))


def ensure_state_dirs() -> None:
    LOGS_DIR.mkdir(parents=True, exist_ok=True)


def atomic_write_text(path: Path, content: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(
        mode="w",
        encoding="utf-8",
        newline="\n",
        dir=path.parent,
        prefix=path.name + ".",
        delete=False,
    ) as handle:
        tmp = Path(handle.name)
        try:
            handle.write(content)
            handle.flush()
            os.fsync(handle.fileno())
        except BaseException:
            tmp.unlink(missing_ok=True)
            raise
    os.replace(tmp, path)


def write_log(name: str, content: str) -> Path:
    ensure_state_dirs()
    path = LOGS_DIR / name
    atomic_write_text(path, content)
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
    atomic_write_text(path, json.dumps(value, ensure_ascii=False, indent=2) + "\n")


def read_json(path: Path) -> dict:
    return json.loads(path.read_text(encoding="utf-8"))


def find_site(manifest: dict, target_id: str) -> dict:
    for site in manifest.get("sites") or []:
        if site.get("id") == target_id:
            return site
    raise LabError(f"target not found in manifest: {target_id}")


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


def parse_go_timeout_seconds(raw_timeout: str) -> int:
    text = raw_timeout.strip()
    if not text or text == "0":
        return DEFAULT_GO_TEST_TIMEOUT_SECONDS
    total = 0.0
    pos = 0
    for match in _GO_DURATION_TOKEN.finditer(text):
        if match.start() != pos:
            return DEFAULT_GO_TEST_TIMEOUT_SECONDS
        total += float(match.group(1)) * _GO_DURATION_UNITS[match.group(2)]
        pos = match.end()
    if pos != len(text) or total <= 0:
        return DEFAULT_GO_TEST_TIMEOUT_SECONDS
    return max(1, int(total)) + GO_TEST_TIMEOUT_GRACE_SECONDS
