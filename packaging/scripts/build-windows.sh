#!/usr/bin/env bash
set -euo pipefail

# Build Windows NoOne native desktop app (WebView2, GUI subsystem) with optional
# platform-matching javagen/ payload placed next to NoOne.exe.
#
# Usage:
#   ./scripts/build-windows.sh [options]
#
# Options:
#   --arch <csv>          Target Windows arch(s): amd64 (default: amd64)
#   --version <ver>       App version (default: version in mygo.json)
#   --out-dir <dir>       Output root directory (default: build)
#   --javagen-dir <dir>   Staged javagen payload directory (default: build/javagen)
#   --jre-root <dir>      Root of per-platform JREs <root>/<platform>/jre (default: build/jre)
#   --build-jre           Run ./scripts/build-jre.sh for windows-amd64 before building
#   --fetch-jmods         Pass --fetch-jmods when --build-jre is enabled
#   --installer           Also build the NSIS installer (omitted by default)
#   --zip                 Package the desktop app folder as <slug>-<version>-windows-<arch>.zip
#   --skip-build-command  Pass -skip-build-command to mygo build
#   --without-jre         Bundle javagen payload without jre/ (output suffix -no-jre; uses host JDK 8+)
#   --without-javagen     Build without javagen/ (BuiltinProvider-only opt-in)
#   -h, --help            Show this help

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
# shellcheck source=packaging/scripts/lib/packaging.sh
source "$ROOT/packaging/scripts/lib/packaging.sh"
APP_NAME="$(read_mygo_string_field "$ROOT" name "noone")"
APP_SLUG="$(read_mygo_string_field "$ROOT" slug "noone")"
APP_EXE="${APP_NAME}.exe"

usage() {
  sed -n '4,23p' "$0" | sed 's/^# \{0,1\}//'
}

ARCHS_CSV="amd64"
VERSION="${RELEASE_VERSION:-$(read_mygo_version "$ROOT")}"
OUT_DIR="$ROOT/build"
JAVAGEN_DIR="$ROOT/build/javagen"
JRE_ROOT="$ROOT/build/jre"
BUILD_JRE=0
FETCH_JMODS=0
BUILD_INSTALLER=0
BUILD_ZIP=0
SKIP_BUILD_COMMAND=0
WITHOUT_JRE=0
WITHOUT_JAVAGEN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch|--archs)
      ARCHS_CSV="${2:?Missing value for $1}"
      shift 2
      ;;
    --version)
      VERSION="${2:?Missing value for $1}"
      shift 2
      ;;
    --out-dir|-o)
      OUT_DIR="${2:?Missing value for $1}"
      shift 2
      ;;
    --javagen-dir)
      JAVAGEN_DIR="${2:?Missing value for $1}"
      shift 2
      ;;
    --jre-root)
      JRE_ROOT="${2:?Missing value for $1}"
      shift 2
      ;;
    --build-jre)
      BUILD_JRE=1
      shift
      ;;
    --fetch-jmods)
      FETCH_JMODS=1
      shift
      ;;
    --installer)
      BUILD_INSTALLER=1
      shift
      ;;
    --zip)
      BUILD_ZIP=1
      shift
      ;;
    --skip-build-command)
      SKIP_BUILD_COMMAND=1
      shift
      ;;
    --without-jre)
      WITHOUT_JRE=1
      shift
      ;;
    --without-javagen)
      WITHOUT_JAVAGEN=1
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

ARCHS=()
PLATFORMS=()
MYGO_PLATFORMS=()
IFS=',' read -r -a RAW_ARCHS <<< "$ARCHS_CSV"
for raw_a in "${RAW_ARCHS[@]}"; do
  raw_a="$(printf '%s' "$raw_a" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' | tr '[:upper:]' '[:lower:]')"
  if [[ -z "$raw_a" ]]; then
    continue
  fi
  platform="$(normalize_platform "windows-${raw_a}")"
  ARCHS+=("$raw_a")
  PLATFORMS+=("$platform")
  MYGO_PLATFORMS+=("windows/${raw_a}")
done

if [[ "${#ARCHS[@]}" -eq 0 ]]; then
  echo "No target Windows architectures specified." >&2
  exit 1
fi
if [[ "$WITHOUT_JRE" == "1" && "$WITHOUT_JAVAGEN" == "1" ]]; then
  echo "--without-jre and --without-javagen are mutually exclusive." >&2
  exit 1
fi
validate_release_version "$VERSION"

STAGED_RES_DIRS=()
STAGED_RES_FILES=()
ZIP_STAGE=""
cleanup() {
  local d f parent
  for f in "${STAGED_RES_FILES[@]+"${STAGED_RES_FILES[@]}"}"; do
    if [[ -n "$f" && -f "$f" ]]; then
      rm -f "$f"
    fi
  done
  for d in "${STAGED_RES_DIRS[@]+"${STAGED_RES_DIRS[@]}"}"; do
    if [[ -n "$d" && -d "$d" ]]; then
      rm -rf "$d"
      parent="$(dirname "$d")"
      rmdir "$parent" 2>/dev/null || true
    fi
  done
  if [[ -n "$ZIP_STAGE" ]]; then
    rm -rf "$ZIP_STAGE"
  fi
  rmdir "$ROOT/resources" 2>/dev/null || true
}
trap cleanup EXIT

if [[ -f "$ROOT/packaging/THIRD_PARTY_NOTICES" ]]; then
  mkdir -p "$ROOT/resources"
  cp -p "$ROOT/packaging/THIRD_PARTY_NOTICES" "$ROOT/resources/THIRD_PARTY_NOTICES"
  STAGED_RES_FILES+=("$ROOT/resources/THIRD_PARTY_NOTICES")
fi

VARIANT_SUFFIX=""
BUILD_OUT_DIR="$OUT_DIR"
if [[ "$WITHOUT_JRE" == "1" ]]; then
  VARIANT_SUFFIX="-no-jre"
  BUILD_OUT_DIR="$OUT_DIR/no-jre"
fi

if [[ "$WITHOUT_JAVAGEN" == "1" ]]; then
  echo "==> WARNING: --without-javagen enabled; NoOne.exe will only support BuiltinProvider"
elif [[ "$WITHOUT_JRE" == "1" ]]; then
  echo "==> 1. Verifying javagen payload (--without-jre lightweight variant)"
  verify_javagen_payload "$JAVAGEN_DIR"

  echo "==> 2. Staging platform-specific resources/windows-<arch>/javagen/ (payload only)"
  for i in "${!ARCHS[@]}"; do
    arch="${ARCHS[$i]}"
    platform="${PLATFORMS[$i]}"
    res_target="$ROOT/resources/${platform}/javagen"
    echo "  -> $platform: $res_target (without JRE)"
    stage_javagen_payload_only "$JAVAGEN_DIR" "$res_target"
    STAGED_RES_DIRS+=("$res_target")
  done
else
  echo "==> 1. Verifying javagen payload and Windows JRE"
  verify_javagen_payload "$JAVAGEN_DIR"

  if [[ "$BUILD_JRE" == "1" ]]; then
    jre_platforms_csv="$(printf '%s\n' "${PLATFORMS[@]}" | paste -sd ',' -)"
    build_jre_args=(--platforms "$jre_platforms_csv" --out-root "$JRE_ROOT" --javagen-dir "$JAVAGEN_DIR")
    if [[ "$FETCH_JMODS" == "1" ]]; then
      build_jre_args+=(--fetch-jmods)
    fi
    "$ROOT/packaging/scripts/build-jre.sh" "${build_jre_args[@]}"
  fi

  echo "==> 2. Staging platform-specific resources/windows-<arch>/javagen/"
  for i in "${!ARCHS[@]}"; do
    arch="${ARCHS[$i]}"
    platform="${PLATFORMS[$i]}"
    resolved_jre="$(resolve_platform_jre "$platform" "$JRE_ROOT" "$JAVAGEN_DIR")"
    res_target="$ROOT/resources/${platform}/javagen"
    echo "  -> $platform: $res_target (JRE: $resolved_jre)"
    stage_javagen_dir "$JAVAGEN_DIR" "$resolved_jre" "$platform" "$res_target"
    STAGED_RES_DIRS+=("$res_target")
  done
fi

MYGO_PLATFORM_ARG="$(printf '%s\n' "${MYGO_PLATFORMS[@]}" | paste -sd ',' -)"
MYGO_ARGS=(
  -platform "$MYGO_PLATFORM_ARG"
  -o "$BUILD_OUT_DIR"
  -version "$VERSION"
)
if [[ "$BUILD_INSTALLER" != "1" ]]; then
  MYGO_ARGS+=(-skip-installer)
fi
if [[ "$SKIP_BUILD_COMMAND" == "1" ]]; then
  MYGO_ARGS+=(-skip-build-command)
fi

echo "==> 3. Running go tool mygo build (${MYGO_PLATFORM_ARG}, variant=${VARIANT_SUFFIX:-standard})"
(
  cd "$ROOT"
  go tool mygo build "${MYGO_ARGS[@]}"
)

echo "==> 4. Verifying Windows desktop app output, javagen injection, installer, and archive"
for i in "${!ARCHS[@]}"; do
  arch="${ARCHS[$i]}"
  platform="${PLATFORMS[$i]}"
  mkdir -p "$OUT_DIR/${platform}"
  exe_path="$BUILD_OUT_DIR/${platform}/${APP_EXE}"
  if [[ ! -f "$exe_path" ]]; then
    echo "Expected Windows executable not found: $exe_path" >&2
    exit 1
  fi
  verify_windows_pe_icon "$exe_path"
  echo "  -> Verified $platform PE icon, manifest, and version resources in ${APP_EXE}"
  if [[ -f "$ROOT/packaging/THIRD_PARTY_NOTICES" && ! -f "$BUILD_OUT_DIR/${platform}/THIRD_PARTY_NOTICES" ]]; then
    echo "Missing THIRD_PARTY_NOTICES next to ${APP_EXE}" >&2
    exit 1
  fi
  if [[ "$WITHOUT_JAVAGEN" != "1" ]]; then
    bundled_javagen="$BUILD_OUT_DIR/${platform}/javagen"
    if [[ ! -d "$bundled_javagen" ]]; then
      echo "Expected javagen directory not found: $bundled_javagen" >&2
      exit 1
    fi
    verify_javagen_payload "$bundled_javagen"
    if [[ "$WITHOUT_JRE" == "1" ]]; then
      if [[ -e "$bundled_javagen/jre" ]]; then
        echo "Unexpected JRE directory inside --without-jre Windows bundle: $bundled_javagen/jre" >&2
        exit 1
      fi
      echo "  -> Verified $platform javagen/ payload (without JRE) next to ${APP_EXE}"
    else
      verify_jre_platform "$platform" "$bundled_javagen/jre"
      echo "  -> Verified $platform javagen/ next to ${APP_EXE}"
    fi
  fi

  raw_installer_name="${APP_SLUG}-setup-${VERSION}-${arch}.exe"
  installer_name="${APP_SLUG}-setup-${VERSION}-${arch}${VARIANT_SUFFIX}.exe"
  if [[ "$BUILD_INSTALLER" == "1" ]]; then
    raw_installer_path="$BUILD_OUT_DIR/${platform}/${raw_installer_name}"
    installer_path="$OUT_DIR/${platform}/${installer_name}"
    if [[ ! -s "$raw_installer_path" ]]; then
      echo "Expected Windows installer not found: $raw_installer_path" >&2
      echo "Install NSIS (makensis) or allow mygo to download NSIS, or omit --installer." >&2
      exit 1
    fi
    if [[ "$(read_hex_bytes "$raw_installer_path" 0 2)" != "4d5a" ]]; then
      echo "Windows installer is not a PE executable: $raw_installer_path" >&2
      exit 1
    fi
    if [[ "$raw_installer_path" != "$installer_path" ]]; then
      cp -p "$raw_installer_path" "$installer_path"
    fi
    echo "  -> Verified $platform NSIS installer $installer_name"
  fi

  if [[ "$BUILD_ZIP" == "1" ]]; then
    ZIP_STAGE="$(mktemp -d "${TMPDIR:-/tmp}/noone-windows-zip-XXXXXX")"
    zip_pkg="${APP_SLUG}-${VERSION}-${platform}${VARIANT_SUFFIX}"
    zip_root="$ZIP_STAGE/$zip_pkg"
    mkdir -p "$zip_root"
    cp -R "$BUILD_OUT_DIR/${platform}/." "$zip_root/"
    rm -f "$zip_root/${raw_installer_name}" "$zip_root/${installer_name}"
    zip_path="$OUT_DIR/${zip_pkg}.zip"
    create_zip_archive "$ZIP_STAGE" "$zip_pkg" "$zip_path"
    zip_entries=("${zip_pkg}/${APP_EXE}")
    if [[ -f "$ROOT/packaging/THIRD_PARTY_NOTICES" ]]; then
      zip_entries+=("${zip_pkg}/THIRD_PARTY_NOTICES")
    fi
    if [[ "$WITHOUT_JAVAGEN" != "1" ]]; then
      zip_entries+=(
        "${zip_pkg}/javagen/javagen-cli.jar"
        "${zip_pkg}/javagen/manifest.json"
      )
      if [[ "$WITHOUT_JRE" != "1" ]]; then
        zip_entries+=("${zip_pkg}/javagen/jre/bin/java.exe")
      fi
    fi
    verify_zip_entries "$zip_path" "${zip_entries[@]}"
    if [[ "$WITHOUT_JRE" == "1" ]] && zip_list_entries "$zip_path" | grep -q "^${zip_pkg}/javagen/jre/"; then
      echo "ZIP verification failed: unexpected javagen/jre/ in no-jre archive $zip_path" >&2
      exit 1
    fi
    echo "  -> Created and verified $zip_path"
    rm -rf "$ZIP_STAGE"
    ZIP_STAGE=""
  fi
done

echo "==> Windows desktop build complete:"
for i in "${!ARCHS[@]}"; do
  arch="${ARCHS[$i]}"
  platform="${PLATFORMS[$i]}"
  ls -lh "$BUILD_OUT_DIR/${platform}/${APP_EXE}"
  if [[ "$BUILD_INSTALLER" == "1" ]]; then
    ls -lh "$OUT_DIR/${platform}/${APP_SLUG}-setup-${VERSION}-${arch}${VARIANT_SUFFIX}.exe"
  fi
  if [[ "$BUILD_ZIP" == "1" ]]; then
    ls -lh "$OUT_DIR/${APP_SLUG}-${VERSION}-${platform}${VARIANT_SUFFIX}.zip"
  fi
done
