#!/usr/bin/env bash
set -euo pipefail

# Generate and publish stable.json, preview.json, notes-stable.json, and notes-preview.json
# to the orphan 'channels' branch via scripts/tools/packaging channel-manifests.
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

generate_manifests() {
  rm -f "$OUT_DIR/stable.json" "$OUT_DIR/preview.json" "$OUT_DIR/notes-stable.json" "$OUT_DIR/notes-preview.json"
  echo "==> Fetching published GitHub Releases for $REPO"
  gh api --paginate --slurp "repos/${REPO}/releases?per_page=100" > "$RAW_RELEASES_JSON"
  (cd "$ROOT" && go run ./scripts/tools/packaging channel-manifests -releases-json "$RAW_RELEASES_JSON" -out-dir "$OUT_DIR")
}

if [[ "$DRY_RUN" == "1" ]]; then
  generate_manifests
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
  generate_manifests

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
    auth_b64="$(printf 'x-access-token:%s' "$GH_TOKEN" | base64 | tr -d '\r\n')"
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
