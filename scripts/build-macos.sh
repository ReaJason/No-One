#!/usr/bin/env bash
set -euo pipefail

# Build macOS NoOne.app and DMG with platform-matching javagen/ injected into
# NoOne.app/Contents/Resources/javagen/, signed via mygo/codesign, and verified.
#
# Usage:
#   ./scripts/build-macos.sh [options]
#
# Options:
#   --arch <csv>          Target macOS arch(s): arm64, amd64, or arm64,amd64 (default: host arch)
#   --sign <identity>     codesign identity (default: MACOS_SIGN_IDENTITY or "-" for ad-hoc)
#   --version <ver>       App/DMG version (default: version in mygo.json)
#   --out-dir <dir>       Output root directory (default: build)
#   --javagen-dir <dir>   Staged javagen payload directory (default: build/javagen)
#   --jre-root <dir>      Root of per-platform JREs <root>/<platform>/jre (default: build/jre)
#   --build-jre           Run ./scripts/build-jre.sh for target darwin arch(s) before building
#   --fetch-jmods         Pass --fetch-jmods when --build-jre is enabled
#   --skip-dmg            Pass -skip-dmg to mygo build
#   --skip-build-command  Pass -skip-build-command to mygo build
#   --skip-notarize       Pass -skip-notarize to mygo build
#   --without-javagen     Build macOS bundle without javagen/ (BuiltinProvider-only opt-in)
#   -h, --help            Show this help

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=scripts/lib/packaging.sh
source "$ROOT/scripts/lib/packaging.sh"

usage() {
  sed -n '4,24p' "$0" | sed 's/^# \{0,1\}//'
}

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "scripts/build-macos.sh must run on macOS (requires codesign and hdiutil)." >&2
  exit 1
fi

HOST_PLATFORM="$(detect_host_platform)"
HOST_ARCH="${HOST_PLATFORM#*-}"

ARCHS_CSV="$HOST_ARCH"
SIGN_IDENTITY="${MACOS_SIGN_IDENTITY:--}"
VERSION="${RELEASE_VERSION:-$(read_mygo_version "$ROOT")}"
OUT_DIR="$ROOT/build"
JAVAGEN_DIR="$ROOT/build/javagen"
JRE_ROOT="$ROOT/build/jre"
BUILD_JRE=0
FETCH_JMODS=0
SKIP_DMG=0
SKIP_BUILD_COMMAND=0
SKIP_NOTARIZE=0
WITHOUT_JAVAGEN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch|--archs)
      ARCHS_CSV="${2:?Missing value for $1}"
      shift 2
      ;;
    --sign)
      SIGN_IDENTITY="${2:?Missing value for $1}"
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
    --skip-dmg)
      SKIP_DMG=1
      shift
      ;;
    --skip-build-command)
      SKIP_BUILD_COMMAND=1
      shift
      ;;
    --skip-notarize)
      SKIP_NOTARIZE=1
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
  case "$raw_a" in
    arm64|amd64)
      ARCHS+=("$raw_a")
      PLATFORMS+=("darwin-${raw_a}")
      MYGO_PLATFORMS+=("darwin/${raw_a}")
      ;;
    *)
      echo "Unsupported macOS arch: '$raw_a' (expected arm64 or amd64)." >&2
      exit 1
      ;;
  esac
done

if [[ "${#ARCHS[@]}" -eq 0 ]]; then
  echo "No target macOS architectures specified." >&2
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
  echo "==> WARNING: --without-javagen enabled; NoOne.app will only support BuiltinProvider"
else
  echo "==> 1. Verifying javagen payload and macOS JRE(s)"
  verify_javagen_payload "$JAVAGEN_DIR"

  if [[ "$BUILD_JRE" == "1" ]]; then
    jre_platforms_csv="$(printf '%s\n' "${PLATFORMS[@]}" | paste -sd ',' -)"
    build_jre_args=(--platforms "$jre_platforms_csv" --out-root "$JRE_ROOT" --javagen-dir "$JAVAGEN_DIR")
    if [[ "$FETCH_JMODS" == "1" ]]; then
      build_jre_args+=(--fetch-jmods)
    fi
    "$ROOT/scripts/build-jre.sh" "${build_jre_args[@]}"
  fi

  echo "==> 2. Staging platform-specific resources/darwin-<arch>/javagen/"
  for arch in "${ARCHS[@]}"; do
    platform="darwin-${arch}"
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
  -sign "$SIGN_IDENTITY"
)
if [[ "$SKIP_DMG" == "1" ]]; then
  MYGO_ARGS+=(-skip-dmg)
fi
if [[ "$SKIP_BUILD_COMMAND" == "1" ]]; then
  MYGO_ARGS+=(-skip-build-command)
fi
if [[ "$SKIP_NOTARIZE" == "1" ]]; then
  MYGO_ARGS+=(-skip-notarize)
fi

echo "==> 3. Running go tool mygo build (${MYGO_PLATFORM_ARG}, sign=${SIGN_IDENTITY})"
(
  cd "$ROOT"
  go tool mygo build "${MYGO_ARGS[@]}"
)

echo "==> 4. Verifying NoOne.app bundle contents, javagen injection, and code signatures"
for arch in "${ARCHS[@]}"; do
  platform="darwin-${arch}"
  app_dir="$OUT_DIR/${platform}/NoOne.app"
  dmg_path="$OUT_DIR/${platform}/noone-${VERSION}-${arch}.dmg"

  if [[ ! -d "$app_dir" ]]; then
    echo "Expected app bundle not found: $app_dir" >&2
    exit 1
  fi

  if [[ "$WITHOUT_JAVAGEN" != "1" ]]; then
    bundled_javagen="$app_dir/Contents/Resources/javagen"
    verify_javagen_payload "$bundled_javagen"
    verify_jre_platform "$platform" "$bundled_javagen/jre"
    echo "  -> Verified $platform javagen/ injected in $bundled_javagen"
  fi

  echo "  -> Verifying bundle signature: codesign --verify --deep --strict $app_dir"
  codesign --verify --deep --strict --verbose=2 "$app_dir"

  if [[ "$WITHOUT_JAVAGEN" != "1" ]]; then
    bundled_java="$app_dir/Contents/Resources/javagen/jre/bin/java"
    echo "  -> Verifying nested JRE binary & dylib signatures"
    codesign --verify --strict --verbose=2 "$bundled_java"

    if [[ -f "$app_dir/Contents/Resources/javagen/jre/lib/jspawnhelper" ]]; then
      codesign --verify --strict "$app_dir/Contents/Resources/javagen/jre/lib/jspawnhelper"
    fi

    while IFS= read -r dylib; do
      codesign --verify --strict "$dylib"
    done < <(find "$app_dir/Contents/Resources/javagen/jre/lib" -type f -name '*.dylib' | LC_ALL=C sort)

    if [[ "$arch" == "$HOST_ARCH" ]]; then
      echo "  -> Smoke-testing signed bundled JVM ($bundled_java -version)"
      "$bundled_java" -version >/dev/null 2>&1
    fi
  fi

  if [[ "$SKIP_DMG" != "1" ]]; then
    if [[ ! -f "$dmg_path" ]]; then
      echo "Expected DMG not found: $dmg_path" >&2
      exit 1
    fi
    echo "  -> Verifying DMG integrity: $dmg_path"
    hdiutil verify "$dmg_path" >/dev/null
    if [[ "$SIGN_IDENTITY" != "-" ]]; then
      echo "  -> Verifying DMG signature: $dmg_path"
      codesign --verify --verbose=2 "$dmg_path"
    fi
  fi
done

echo "==> macOS packaging & verification complete:"
for arch in "${ARCHS[@]}"; do
  ls -ldh "$OUT_DIR/darwin-${arch}/NoOne.app"
  if [[ "$SKIP_DMG" != "1" ]]; then
    ls -lh "$OUT_DIR/darwin-${arch}/noone-${VERSION}-${arch}.dmg"
  fi
done
