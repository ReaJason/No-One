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
#   --skip-build-command  Pass -skip-build-command to mygo build
#   --without-javagen     Build without javagen/ (BuiltinProvider-only opt-in)
#   -h, --help            Show this help

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=scripts/lib/packaging.sh
source "$ROOT/scripts/lib/packaging.sh"

usage() {
  sed -n '4,21p' "$0" | sed 's/^# \{0,1\}//'
}

ARCHS_CSV="amd64"
VERSION="${RELEASE_VERSION:-$(read_mygo_version "$ROOT")}"
OUT_DIR="$ROOT/build"
JAVAGEN_DIR="$ROOT/build/javagen"
JRE_ROOT="$ROOT/build/jre"
BUILD_JRE=0
FETCH_JMODS=0
BUILD_INSTALLER=0
SKIP_BUILD_COMMAND=0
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
    --skip-build-command)
      SKIP_BUILD_COMMAND=1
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

STAGED_RES_DIRS=()
cleanup() {
  local d parent
  for d in "${STAGED_RES_DIRS[@]+"${STAGED_RES_DIRS[@]}"}"; do
    if [[ -n "$d" && -d "$d" ]]; then
      rm -rf "$d"
      parent="$(dirname "$d")"
      rmdir "$parent" 2>/dev/null || true
    fi
  done
  rmdir "$ROOT/resources" 2>/dev/null || true
}
trap cleanup EXIT

if [[ "$WITHOUT_JAVAGEN" == "1" ]]; then
  echo "==> WARNING: --without-javagen enabled; NoOne.exe will only support BuiltinProvider"
else
  echo "==> 1. Verifying javagen payload and Windows JRE"
  verify_javagen_payload "$JAVAGEN_DIR"

  if [[ "$BUILD_JRE" == "1" ]]; then
    jre_platforms_csv="$(printf '%s\n' "${PLATFORMS[@]}" | paste -sd ',' -)"
    build_jre_args=(--platforms "$jre_platforms_csv" --out-root "$JRE_ROOT" --javagen-dir "$JAVAGEN_DIR")
    if [[ "$FETCH_JMODS" == "1" ]]; then
      build_jre_args+=(--fetch-jmods)
    fi
    "$ROOT/scripts/build-jre.sh" "${build_jre_args[@]}"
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
  -o "$OUT_DIR"
  -version "$VERSION"
)
if [[ "$BUILD_INSTALLER" != "1" ]]; then
  MYGO_ARGS+=(-skip-installer)
fi
if [[ "$SKIP_BUILD_COMMAND" == "1" ]]; then
  MYGO_ARGS+=(-skip-build-command)
fi

echo "==> 3. Running go tool mygo build (${MYGO_PLATFORM_ARG})"
(
  cd "$ROOT"
  go tool mygo build "${MYGO_ARGS[@]}"
)

echo "==> 4. Verifying Windows desktop app output and javagen injection"
for i in "${!ARCHS[@]}"; do
  arch="${ARCHS[$i]}"
  platform="${PLATFORMS[$i]}"
  exe_path="$OUT_DIR/${platform}/NoOne.exe"
  if [[ ! -f "$exe_path" ]]; then
    echo "Expected Windows executable not found: $exe_path" >&2
    exit 1
  fi
  if [[ "$WITHOUT_JAVAGEN" != "1" ]]; then
    bundled_javagen="$OUT_DIR/${platform}/javagen"
    if [[ ! -d "$bundled_javagen" ]]; then
      echo "Expected javagen directory not found: $bundled_javagen" >&2
      exit 1
    fi
    verify_javagen_payload "$bundled_javagen"
    verify_jre_platform "$platform" "$bundled_javagen/jre"
    echo "  -> Verified $platform javagen/ next to NoOne.exe"
  fi
done

echo "==> Windows desktop build complete:"
for platform in "${PLATFORMS[@]}"; do
  ls -lh "$OUT_DIR/${platform}/NoOne.exe"
done
