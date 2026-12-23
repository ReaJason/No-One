#!/usr/bin/env bash
set -euo pipefail

# NoOne installer for macOS and Linux (Bash 3.2+ compatible).
# Downloads release artifacts via curl (no browser com.apple.quarantine flag on macOS),
# verifies SHA-256 against SHA256SUMS.txt, and installs NoOne.app (from .dmg on macOS)
# or the standalone Linux archive.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/ReaJason/No-One/master/scripts/install.sh | bash
#   curl -fsSL ... | bash -s -- --prerelease [--no-jre] [--headless]
#
# Options:
#   --prerelease          Install from the preview channel (alias for --channel preview)
#   --channel <name>      Release channel: stable or preview (default: stable)
#   --version <ver>       Install an exact version or tag (e.g. 0.1.0-alpha.1 or v0.1.0-alpha.1)
#   --no-jre              Install the lightweight -no-jre variant (requires host JDK 8+)
#   --headless            On macOS, also symlink noone CLI to NoOne.app/Contents/MacOS/NoOne (Linux always installs headless archive)
#   --app-dir <dir>       macOS .app install directory (default: /Applications, fallback ~/Applications)
#   --bin-dir <dir>       CLI symlink directory (default: ~/.local/bin)
#   --share-dir <dir>     Standalone archive directory (default: ~/.local/share)
#   --repo <owner/name>   GitHub repository (default: ReaJason/No-One)
#   --feed-url <url>      Custom feed base URL serving <channel>.json and download/<tag>/*
#   --proxy <url>         HTTP/HTTPS/SOCKS5 proxy URL for curl
#   --mirror <prefix>     URL prefix prepended to GitHub download URLs
#   --uninstall           Remove installed NoOne binaries/app (preserves ~/.noone workspace data)
#   -h, --help            Show this help

REPO="${NOONE_INSTALL_REPO:-ReaJason/No-One}"
CHANNEL="${NOONE_INSTALL_CHANNEL:-stable}"
VERSION="${NOONE_INSTALL_VERSION:-}"
NO_JRE=0
HEADLESS=0
APP_DIR=""
APP_DIR_EXPLICIT=0
BIN_DIR="${NOONE_BIN_DIR:-$HOME/.local/bin}"
SHARE_DIR="${NOONE_SHARE_DIR:-$HOME/.local/share}"
FEED_URL="${NOONE_UPDATE_FEED:-}"
PROXY_URL="${NOONE_INSTALL_PROXY:-}"
MIRROR_PREFIX="${NOONE_INSTALL_MIRROR:-}"
UNINSTALL=0

usage() {
  sed -n '/^# Usage:/,/^#   -h, --help/p' "$0" | sed 's/^# \{0,1\}//'
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --prerelease)
      CHANNEL="preview"
      shift
      ;;
    --channel)
      CHANNEL="${2:?Missing value for --channel}"
      shift 2
      ;;
    --version)
      VERSION="${2:?Missing value for --version}"
      shift 2
      ;;
    --no-jre)
      NO_JRE=1
      shift
      ;;
    --headless)
      HEADLESS=1
      shift
      ;;
    --app-dir)
      APP_DIR="${2:?Missing value for --app-dir}"
      APP_DIR_EXPLICIT=1
      shift 2
      ;;
    --bin-dir)
      BIN_DIR="${2:?Missing value for --bin-dir}"
      shift 2
      ;;
    --share-dir)
      SHARE_DIR="${2:?Missing value for --share-dir}"
      shift 2
      ;;
    --repo)
      REPO="${2:?Missing value for --repo}"
      shift 2
      ;;
    --feed-url)
      FEED_URL="${2:?Missing value for --feed-url}"
      shift 2
      ;;
    --proxy)
      PROXY_URL="${2:?Missing value for --proxy}"
      shift 2
      ;;
    --mirror)
      MIRROR_PREFIX="${2:?Missing value for --mirror}"
      shift 2
      ;;
    --uninstall)
      UNINSTALL=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

case "$CHANNEL" in
  stable|preview) ;;
  *)
    echo "Unsupported channel '$CHANNEL' (expected stable or preview)." >&2
    exit 1
    ;;
esac

UNAME_S="$(uname -s)"
UNAME_M="$(uname -m)"
case "$UNAME_S" in
  Darwin) OS="darwin" ;;
  Linux)  OS="linux" ;;
  *)
    echo "Unsupported OS '$UNAME_S'. On Windows, download the installer or ZIP from GitHub Releases." >&2
    exit 1
    ;;
esac
case "$UNAME_M" in
  arm64|aarch64) ARCH="arm64" ;;
  x86_64|amd64)  ARCH="amd64" ;;
  *)
    echo "Unsupported CPU architecture '$UNAME_M' (expected arm64 or amd64)." >&2
    exit 1
    ;;
esac

if [[ "$OS" == "linux" ]]; then
  HEADLESS=1
fi

if [[ "$UNINSTALL" == "1" ]]; then
  if [[ "$OS" == "darwin" ]]; then
    for candidate in "${APP_DIR:-/Applications}/NoOne.app" "$HOME/Applications/NoOne.app"; do
      if [[ -d "$candidate" ]]; then
        echo "Removing $candidate"
        rm -rf "$candidate"
      fi
    done
  fi
  if [[ -L "$BIN_DIR/noone" || -f "$BIN_DIR/noone" ]]; then
    echo "Removing $BIN_DIR/noone"
    rm -f "$BIN_DIR/noone"
  fi
  if [[ -d "$SHARE_DIR/noone" ]]; then
    echo "Removing $SHARE_DIR/noone"
    rm -rf "$SHARE_DIR/noone"
  fi
  if [[ "$OS" == "linux" ]]; then
    rm -f "$HOME/.local/share/applications/noone.desktop" \
          "$HOME/.local/share/icons/hicolor/512x512/apps/noone.png"
  fi
  echo "NoOne uninstalled. User workspace data in ~/.noone was preserved."
  exit 0
fi

if ! command -v curl >/dev/null 2>&1; then
  echo "curl is required to install NoOne." >&2
  exit 1
fi

CURL_ARGS=(-fsSL --retry 3 --retry-delay 2)
if [[ -n "$PROXY_URL" ]]; then
  CURL_ARGS+=(--proxy "$PROXY_URL")
fi

apply_mirror() {
  local raw_url="$1"
  if [[ -n "$MIRROR_PREFIX" && -z "$FEED_URL" ]]; then
    printf '%s%s\n' "$MIRROR_PREFIX" "$raw_url"
  else
    printf '%s\n' "$raw_url"
  fi
}

sha256_file() {
  local path="$1"
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$path" | awk '{print $1}'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$path" | awk '{print $1}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "$path" | awk '{print $NF}'
  else
    echo "No SHA-256 verification tool found (need shasum, sha256sum, or openssl)." >&2
    return 1
  fi
}

extract_json_field() {
  local field="$1"
  if command -v python3 >/dev/null 2>&1; then
    python3 -c 'import json,sys; d=json.load(sys.stdin); print(d.get(sys.argv[1],""))' "$field"
  else
    sed -nE "s/.*\"${field}\"[[:space:]]*:[[:space:]]*\"([^\"]*)\".*/\1/p" | head -n 1
  fi
}

resolve_version_from_feed() {
  local manifest_url json ver tag
  if [[ -n "$FEED_URL" ]]; then
    manifest_url="${FEED_URL%/}/channels/${CHANNEL}.json"
    if ! json="$(curl "${CURL_ARGS[@]}" "$manifest_url" 2>/dev/null)"; then
      manifest_url="${FEED_URL%/}/${CHANNEL}.json"
      json="$(curl "${CURL_ARGS[@]}" "$manifest_url" 2>/dev/null || true)"
    fi
  else
    manifest_url="$(apply_mirror "https://raw.githubusercontent.com/${REPO}/channels/${CHANNEL}.json")"
    json="$(curl "${CURL_ARGS[@]}" "$manifest_url" 2>/dev/null || true)"
  fi
  if [[ -n "$json" ]]; then
    ver="$(printf '%s' "$json" | extract_json_field version)"
    tag="$(printf '%s' "$json" | extract_json_field tag)"
    if [[ -n "$ver" ]]; then
      VERSION="${ver#v}"
      TAG="${tag:-v${VERSION}}"
      return 0
    fi
  fi
  if [[ -n "$FEED_URL" ]]; then
    echo "Failed to resolve version from custom feed: $manifest_url" >&2
    return 1
  fi
  # Fallback to GitHub Releases API when channels branch has not been initialized yet.
  local api_url rel_json
  if [[ "$CHANNEL" == "stable" ]]; then
    api_url="https://api.github.com/repos/${REPO}/releases/latest"
    if rel_json="$(curl "${CURL_ARGS[@]}" -H "Accept: application/vnd.github+json" "$api_url" 2>/dev/null)"; then
      tag="$(printf '%s' "$rel_json" | extract_json_field tag_name)"
      if [[ -n "$tag" ]]; then
        TAG="$tag"
        VERSION="${tag#v}"
        return 0
      fi
    fi
  else
    api_url="https://api.github.com/repos/${REPO}/releases?per_page=20"
    if command -v python3 >/dev/null 2>&1 && rel_json="$(curl "${CURL_ARGS[@]}" -H "Accept: application/vnd.github+json" "$api_url" 2>/dev/null)"; then
      tag="$(printf '%s' "$rel_json" | python3 -c 'import json,sys
rels = [r for r in json.load(sys.stdin) if not r.get("draft")]
print(rels[0]["tag_name"] if rels else "")')"
      if [[ -n "$tag" ]]; then
        TAG="$tag"
        VERSION="${tag#v}"
        return 0
      fi
    fi
  fi
  echo "Unable to find a published NoOne release for channel '$CHANNEL'." >&2
  if [[ "$CHANNEL" == "stable" ]]; then
    echo "Hint: if only pre-releases are published, re-run with --prerelease." >&2
  fi
  return 1
}

TAG=""
if [[ -n "$VERSION" ]]; then
  VERSION="${VERSION#v}"
  TAG="v${VERSION}"
else
  resolve_version_from_feed
fi

VARIANT_SUFFIX=""
if [[ "$NO_JRE" == "1" ]]; then
  VARIANT_SUFFIX="-no-jre"
fi

if [[ "$OS" == "darwin" ]]; then
  ASSET_NAME="noone-${VERSION}-${ARCH}${VARIANT_SUFFIX}.dmg"
else
  ASSET_NAME="noone-${VERSION}-linux-${ARCH}${VARIANT_SUFFIX}.tar.gz"
fi

if [[ -n "$FEED_URL" ]]; then
  BASE_DOWNLOAD_URL="${FEED_URL%/}/download/${TAG}"
else
  BASE_DOWNLOAD_URL="$(apply_mirror "https://github.com/${REPO}/releases/download/${TAG}")"
fi

ASSET_URL="${BASE_DOWNLOAD_URL}/${ASSET_NAME}"
SUMS_URL="${BASE_DOWNLOAD_URL}/SHA256SUMS.txt"

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/noone-install-XXXXXX")"
MOUNT_DIR=""
cleanup() {
  if [[ -n "$MOUNT_DIR" && -d "$MOUNT_DIR" ]]; then
    hdiutil detach "$MOUNT_DIR" -force >/dev/null 2>&1 || true
  fi
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

echo "==> Installing NoOne ${TAG} (${OS}/${ARCH}${VARIANT_SUFFIX}, channel=${CHANNEL})"
echo "  -> Downloading SHA256SUMS.txt"
curl "${CURL_ARGS[@]}" "$SUMS_URL" -o "$TMP_DIR/SHA256SUMS.txt"

EXPECTED_SHA="$(awk -v target="$ASSET_NAME" '
  {
    name = $2
    sub(/^\*/, "", name)
    if (name == target) {
      print tolower($1)
      exit
    }
  }
' "$TMP_DIR/SHA256SUMS.txt")"

if [[ -z "$EXPECTED_SHA" ]]; then
  echo "Asset '$ASSET_NAME' not listed in SHA256SUMS.txt from $SUMS_URL" >&2
  exit 1
fi

echo "  -> Downloading $ASSET_NAME"
curl "${CURL_ARGS[@]}" "$ASSET_URL" -o "$TMP_DIR/$ASSET_NAME"

ACTUAL_SHA="$(sha256_file "$TMP_DIR/$ASSET_NAME" | tr '[:upper:]' '[:lower:]')"
if [[ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]]; then
  echo "SHA-256 checksum mismatch for $ASSET_NAME!" >&2
  echo "  expected: $EXPECTED_SHA" >&2
  echo "  actual:   $ACTUAL_SHA" >&2
  exit 1
fi
echo "  -> Verified SHA-256: $ACTUAL_SHA"

if [[ "$OS" == "darwin" ]]; then
  if [[ "$APP_DIR_EXPLICIT" != "1" ]]; then
    if [[ -w "/Applications" ]]; then
      APP_DIR="/Applications"
    else
      APP_DIR="$HOME/Applications"
    fi
  fi
  mkdir -p "$APP_DIR"
  MOUNT_DIR="$TMP_DIR/dmg_mount"
  mkdir -p "$MOUNT_DIR"
  echo "  -> Mounting $ASSET_NAME"
  hdiutil attach -nobrowse -readonly -noverify -noautoopen -mountpoint "$MOUNT_DIR" "$TMP_DIR/$ASSET_NAME" </dev/null >/dev/null
  SRC_APP="$MOUNT_DIR/NoOne.app"
  if [[ ! -d "$SRC_APP" ]]; then
    echo "Mounted DMG does not contain NoOne.app" >&2
    exit 1
  fi
  DEST_APP="${APP_DIR%/}/NoOne.app"
  STAGE_APP="${APP_DIR%/}/.NoOne.app.new.$$"
  BACKUP_APP="${APP_DIR%/}/.NoOne.app.old.$$"
  rm -rf "$STAGE_APP" "$BACKUP_APP"
  ditto "$SRC_APP" "$STAGE_APP"
  hdiutil detach "$MOUNT_DIR" >/dev/null 2>&1 || hdiutil detach "$MOUNT_DIR" -force >/dev/null 2>&1 || true
  MOUNT_DIR=""
  if command -v xattr >/dev/null 2>&1; then
    xattr -dr com.apple.quarantine "$STAGE_APP" 2>/dev/null || true
  fi
  if [[ -d "$DEST_APP" ]]; then
    mv "$DEST_APP" "$BACKUP_APP"
  fi
  if ! mv "$STAGE_APP" "$DEST_APP"; then
    if [[ -d "$BACKUP_APP" ]]; then
      mv "$BACKUP_APP" "$DEST_APP" || true
    fi
    echo "Failed to move NoOne.app into $DEST_APP" >&2
    exit 1
  fi
  rm -rf "$BACKUP_APP"
  echo "==> Installed NoOne.app to $DEST_APP"
  if [[ "$HEADLESS" == "1" ]]; then
    mkdir -p "$BIN_DIR"
    ln -sf "$DEST_APP/Contents/MacOS/NoOne" "$BIN_DIR/noone"
    echo "    CLI symlink: $BIN_DIR/noone"
    echo "    Headless launch: noone -headless"
    case ":${PATH}:" in
      *":${BIN_DIR}:"*) ;;
      *)
        echo "    Note: add $BIN_DIR to your PATH to run 'noone' directly."
        ;;
    esac
  fi
  if [[ "$NO_JRE" == "1" ]]; then
    echo "    Variant: lightweight (-no-jre); requires host JDK 8+ (configurable in Settings -> Workspace)."
  fi
  echo "    Launch with: open \"$DEST_APP\""
  exit 0
fi

# Standalone / Linux / macOS --headless installation.
EXTRACT_DIR="$TMP_DIR/extract"
mkdir -p "$EXTRACT_DIR" "$SHARE_DIR" "$BIN_DIR"
tar -xzf "$TMP_DIR/$ASSET_NAME" -C "$EXTRACT_DIR"

PKG_DIR="$EXTRACT_DIR/noone-${VERSION}-${OS}-${ARCH}${VARIANT_SUFFIX}"
if [[ ! -d "$PKG_DIR" ]]; then
  PKG_DIR="$(find "$EXTRACT_DIR" -mindepth 1 -maxdepth 1 -type d | head -n 1)"
fi
if [[ -z "$PKG_DIR" || ! -x "$PKG_DIR/noone" ]]; then
  echo "Extracted archive does not contain an executable 'noone' binary." >&2
  exit 1
fi

DEST_DIR="${SHARE_DIR%/}/noone"
STAGE_DIR="${SHARE_DIR%/}/.noone.new.$$"
BACKUP_DIR="${SHARE_DIR%/}/.noone.old.$$"
rm -rf "$STAGE_DIR" "$BACKUP_DIR"
mv "$PKG_DIR" "$STAGE_DIR"
if [[ -d "$DEST_DIR" ]]; then
  mv "$DEST_DIR" "$BACKUP_DIR"
fi
if ! mv "$STAGE_DIR" "$DEST_DIR"; then
  if [[ -d "$BACKUP_DIR" ]]; then
    mv "$BACKUP_DIR" "$DEST_DIR" || true
  fi
  echo "Failed to install NoOne into $DEST_DIR" >&2
  exit 1
fi
rm -rf "$BACKUP_DIR"
ln -sf "$DEST_DIR/noone" "$BIN_DIR/noone"

if [[ "$OS" == "linux" ]]; then
  if [[ -f "$DEST_DIR/noone.desktop" ]]; then
    mkdir -p "$HOME/.local/share/applications"
    sed "s|^Exec=.*|Exec=$BIN_DIR/noone|" "$DEST_DIR/noone.desktop" > "$HOME/.local/share/applications/noone.desktop"
  fi
  if [[ -f "$DEST_DIR/noone.png" ]]; then
    mkdir -p "$HOME/.local/share/icons/hicolor/512x512/apps"
    cp -p "$DEST_DIR/noone.png" "$HOME/.local/share/icons/hicolor/512x512/apps/noone.png"
  fi
fi

echo "==> Installed NoOne to $DEST_DIR"
echo "    Binary symlink: $BIN_DIR/noone"
if [[ "$NO_JRE" == "1" ]]; then
  echo "    Variant: lightweight (-no-jre); requires host JDK 8+ (configurable in Settings -> Workspace)."
fi
case ":${PATH}:" in
  *":${BIN_DIR}:"*) ;;
  *)
    echo "    Note: add $BIN_DIR to your PATH to run 'noone' directly."
    ;;
esac
