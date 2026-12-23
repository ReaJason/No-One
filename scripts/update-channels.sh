#!/usr/bin/env bash
set -euo pipefail

# Generate and publish stable.json and preview.json channel manifests to the orphan
# 'channels' branch using SemVer 2.0 ordering via scripts/tools/packaging semver-pick.
#
# Environment:
#   GITHUB_REPOSITORY  owner/repo (required unless --repo is given)
#   GH_TOKEN           GitHub token with contents:write for gh API + git push
#
# Usage:
#   ./scripts/update-channels.sh [--repo owner/repo] [--dry-run] [--out-dir <dir>]

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
REPO="${GITHUB_REPOSITORY:-ReaJason/No-One}"
DRY_RUN=0
OUT_DIR=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --repo)
      REPO="${2:?Missing value for --repo}"
      shift 2
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    --out-dir)
      OUT_DIR="${2:?Missing value for --out-dir}"
      shift 2
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/noone-channels-XXXXXX")"
cleanup() {
  rm -rf "$WORK_DIR"
}
trap cleanup EXIT

if [[ -z "$OUT_DIR" ]]; then
  OUT_DIR="$WORK_DIR/manifests"
fi
mkdir -p "$OUT_DIR"

RAW_RELEASES_JSON="$WORK_DIR/releases-raw.json"
RELEASES_JSON="$WORK_DIR/releases.json"
echo "==> Fetching published GitHub Releases for $REPO"
gh api --paginate --slurp "repos/${REPO}/releases?per_page=100" > "$RAW_RELEASES_JSON"
python3 -I - "$RAW_RELEASES_JSON" "$RELEASES_JSON" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as src:
    pages = json.load(src)
flat = []
for page in pages:
    if isinstance(page, list):
        flat.extend(page)
published = [r for r in flat if not r.get("draft")]
with open(sys.argv[2], "w", encoding="utf-8") as f:
    json.dump(published, f, ensure_ascii=False, indent=2)
PY

write_channel_manifest() {
  local channel="$1"
  local allow_pre="$2"
  local tags_file="$WORK_DIR/${channel}-tags.txt"
  python3 -I - "$RELEASES_JSON" "$allow_pre" > "$tags_file" <<'PY'
import json, sys
rels = json.load(open(sys.argv[1], encoding="utf-8"))
allow_pre = sys.argv[2] == "true"
for r in rels:
    tag = (r.get("tag_name") or "").strip()
    if not tag:
        continue
    is_pre = bool(r.get("prerelease")) or ("-" in tag.lstrip("v"))
    if not allow_pre and is_pre:
        continue
    print(tag)
PY

  local best_tag=""
  if [[ -s "$tags_file" ]]; then
    best_tag="$(cd "$ROOT" && go run ./scripts/tools/packaging semver-pick -channel "$channel" -allow-empty < "$tags_file" || true)"
  fi

  local out_file="$OUT_DIR/${channel}.json"
  local notes_file="$OUT_DIR/notes-${channel}.json"
  if [[ -z "$best_tag" ]]; then
    rm -f "$out_file" "$notes_file"
    echo "  -> ${channel}: no matching release"
    return 0
  fi

  python3 -I - "$RELEASES_JSON" "$channel" "$best_tag" "$out_file" "$notes_file" "$allow_pre" <<'PY'
import json, re, sys

rels = json.load(open(sys.argv[1], encoding="utf-8"))
channel, best_tag, out_file, notes_file = sys.argv[2], sys.argv[3], sys.argv[4], sys.argv[5]
allow_pre = sys.argv[6] == "true"

STRIPPED_PREFIXES = (
    "download & installation guide",
    "按系统与架构下载指南",
    "download",
    "install",
    "安装",
    "安裝",
    "インストール",
    "macos gatekeeper note",
    "macos 首次启动说明",
    "signing & verification",
    "签名与校验",
    "new contributors",
    "新贡献者",
)
RE_HEADING = re.compile(r"^(#{1,6})\s+(.+?)\s*#*\s*$")
RE_TOP_TITLE = re.compile(r"^noone\s+v?\d+\.\d+\.\d+", re.IGNORECASE)
RE_PRERELEASE_NOTICE = re.compile(r"^>\s*pre-release build\b", re.IGNORECASE)
RE_FULL_CHANGELOG = re.compile(r"^\*{0,2}full changelog\*{0,2}\s*:", re.IGNORECASE)
RE_GH_PR = re.compile(r"^(\s*)[*-]\s+(.+?)\s+by\s+@[A-Za-z0-9_-]+\s+in\s+(https://github\.com/[^/\s]+/[^/\s]+/pull/(\d+))\s*$")
RE_SEMVER = re.compile(r"^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$")

def semver_key(v: str):
    m = RE_SEMVER.match(v.strip())
    if not m:
        return None
    major, minor, patch = int(m.group(1)), int(m.group(2)), int(m.group(3))
    pre = m.group(4) or ""
    if not pre:
        return (major, minor, patch, 1, ())
    parts = []
    for tok in pre.split("."):
        if tok.isdigit():
            parts.append((0, int(tok), ""))
        else:
            parts.append((1, 0, tok))
    return (major, minor, patch, 0, tuple(parts))

def is_stripped_heading(title: str) -> bool:
    low = title.strip().lower()
    for prefix in STRIPPED_PREFIXES:
        if low == prefix or low.startswith(prefix + " ") or low.startswith(prefix + "/") or low.startswith(prefix + " /"):
            return True
    return False

def extract_changelog(raw: str) -> str:
    text = (raw or "").replace("\r\n", "\n").replace("\r", "\n")
    out = []
    skip_level = 0
    in_fence = False
    for line in text.split("\n"):
        trimmed = line.strip()
        if trimmed.startswith("```"):
            in_fence = not in_fence
            if skip_level == 0:
                out.append(line)
            continue
        if not in_fence:
            m = RE_HEADING.match(line)
            if m:
                level, title = len(m.group(1)), m.group(2).strip()
                if skip_level > 0 and level <= skip_level:
                    skip_level = 0
                if skip_level == 0:
                    if RE_TOP_TITLE.match(title):
                        continue
                    if is_stripped_heading(title):
                        skip_level = level
                        continue
            if skip_level > 0:
                continue
            if RE_PRERELEASE_NOTICE.match(trimmed) or RE_FULL_CHANGELOG.match(trimmed):
                continue
            pr = RE_GH_PR.match(line)
            if pr:
                line = f"{pr.group(1)}- {pr.group(2).strip()} ([#{pr.group(4)}]({pr.group(3)}))"
            elif line.lstrip(" \t").startswith("* "):
                idx = line.index("* ")
                line = line[:idx] + "- " + line[idx + 2:]
        if skip_level == 0:
            out.append(line.rstrip(" \t"))
    cleaned = []
    prev_blank = True
    for line in out:
        if not line.strip():
            if not prev_blank:
                cleaned.append("")
            prev_blank = True
            continue
        cleaned.append(line)
        prev_blank = False
    while cleaned and cleaned[-1] == "":
        cleaned.pop()
    return "\n".join(cleaned)

match = next((r for r in rels if (r.get("tag_name") or "").strip() == best_tag), None)
if match is None:
    raise SystemExit(f"selected tag {best_tag} not found in releases")
version = best_tag.lstrip("v")
is_pre = bool(match.get("prerelease")) or ("-" in version)
manifest = {
    "channel": channel,
    "version": version,
    "tag": best_tag,
    "prerelease": is_pre,
    "published_at": match.get("published_at") or "",
    "url": match.get("html_url") or "",
    "notes": extract_changelog(match.get("body") or ""),
}
with open(out_file, "w", encoding="utf-8") as f:
    json.dump(manifest, f, ensure_ascii=False, indent=2)
    f.write("\n")

note_entries = []
seen = set()
for r in rels:
    tag = (r.get("tag_name") or "").strip()
    if not tag:
        continue
    ver = tag.lstrip("v")
    key = semver_key(ver)
    if key is None or ver in seen:
        continue
    r_pre = bool(r.get("prerelease")) or ("-" in ver)
    if not allow_pre and r_pre:
        continue
    notes = extract_changelog(r.get("body") or "")
    if not notes:
        continue
    seen.add(ver)
    note_entries.append((key, {
        "version": ver,
        "tag": tag,
        "published_at": r.get("published_at") or "",
        "url": r.get("html_url") or "",
        "notes": notes,
    }))
note_entries.sort(key=lambda item: item[0], reverse=True)
notes_feed = {
    "channel": channel,
    "releases": [entry for _, entry in note_entries[:40]],
}
with open(notes_file, "w", encoding="utf-8") as f:
    json.dump(notes_feed, f, ensure_ascii=False, indent=2)
    f.write("\n")
PY
  echo "  -> ${channel}: ${best_tag}"
  cat "$out_file"
}

write_channel_manifest stable false
write_channel_manifest preview true

if [[ "$DRY_RUN" == "1" ]]; then
  echo "==> Dry run complete; skipping push to 'channels' branch."
  exit 0
fi

GIT_DIR_TMP="$WORK_DIR/repo"
mkdir -p "$GIT_DIR_TMP"
if [[ -n "${GH_TOKEN:-}" ]]; then
  REMOTE_URL="https://github.com/${REPO}.git"
else
  REMOTE_URL="$(git -C "$ROOT" remote get-url origin)"
fi

for attempt in 1 2 3 4 5; do
  rm -rf "$GIT_DIR_TMP"
  mkdir -p "$GIT_DIR_TMP"
  git -C "$GIT_DIR_TMP" init -q
  git -C "$GIT_DIR_TMP" config user.name "github-actions[bot]"
  git -C "$GIT_DIR_TMP" config user.email "41898282+github-actions[bot]@users.noreply.github.com"
  git -C "$GIT_DIR_TMP" remote add origin "$REMOTE_URL"

  existing_header="$(git -C "$ROOT" config --get http.https://github.com/.extraheader || true)"
  if [[ -n "$existing_header" ]]; then
    git -C "$GIT_DIR_TMP" config http.https://github.com/.extraheader "$existing_header"
  elif [[ -n "${GH_TOKEN:-}" ]]; then
    auth_b64="$(python3 -I -c 'import base64,os; print(base64.b64encode(("x-access-token:" + os.environ["GH_TOKEN"]).encode()).decode())')"
    git -C "$GIT_DIR_TMP" config http.https://github.com/.extraheader "AUTHORIZATION: basic ${auth_b64}"
  fi

  if git -C "$GIT_DIR_TMP" fetch --depth=1 origin channels 2>/dev/null; then
    git -C "$GIT_DIR_TMP" checkout -q -B channels FETCH_HEAD
  else
    git -C "$GIT_DIR_TMP" checkout -q --orphan channels
  fi

  rm -f "$GIT_DIR_TMP/stable.json" "$GIT_DIR_TMP/preview.json" "$GIT_DIR_TMP/notes-stable.json" "$GIT_DIR_TMP/notes-preview.json"
  for f in stable.json preview.json notes-stable.json notes-preview.json; do
    if [[ -f "$OUT_DIR/$f" ]]; then
      cp "$OUT_DIR/$f" "$GIT_DIR_TMP/$f"
    fi
  done

  git -C "$GIT_DIR_TMP" add -A
  if git -C "$GIT_DIR_TMP" diff --cached --quiet; then
    echo "==> Channels branch is already up to date."
    exit 0
  fi

  git -C "$GIT_DIR_TMP" commit -q -m "chore(channels): update release channel manifests"
  if git -C "$GIT_DIR_TMP" push origin channels; then
    echo "==> Published channel manifests to 'channels' branch."
    exit 0
  fi

  echo "  -> Push conflict on 'channels' branch (attempt $attempt/5); retrying..."
  sleep $((attempt * 2))
done

echo "Failed to push channel manifests after 5 attempts." >&2
exit 1
