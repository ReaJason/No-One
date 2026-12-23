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
  if [[ -z "$best_tag" ]]; then
    rm -f "$out_file"
    echo "  -> ${channel}: no matching release"
    return 0
  fi

  python3 -I - "$RELEASES_JSON" "$channel" "$best_tag" "$out_file" <<'PY'
import json, sys
rels = json.load(open(sys.argv[1], encoding="utf-8"))
channel, best_tag, out_file = sys.argv[2], sys.argv[3], sys.argv[4]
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
}
with open(out_file, "w", encoding="utf-8") as f:
    json.dump(manifest, f, ensure_ascii=False, indent=2)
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

  rm -f "$GIT_DIR_TMP/stable.json" "$GIT_DIR_TMP/preview.json"
  for f in stable.json preview.json; do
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
