#!/usr/bin/env bash
set -euo pipefail

# Build Linux NoOne native desktop app (GTK4 + WebKitGTK 6.0) with optional
# platform-matching javagen/ payload and package as .tar.gz release archive.
#
# Usage:
#   ./scripts/build-linux.sh [options]
#
# Options:
#   --arch <csv>          Target Linux arch(s): amd64,arm64 (default: amd64,arm64)
#   --version <ver>       App version (default: version in mygo.json)
#   --out-dir <dir>       Output root directory (default: build)
#   --javagen-dir <dir>   Staged javagen payload directory (default: build/javagen)
#   --jre-root <dir>      Root of per-platform JREs <root>/<platform>/jre (default: build/jre)
#   --build-jre           Run ./scripts/build-jre.sh for target Linux platforms before building
#   --fetch-jmods         Pass --fetch-jmods when --build-jre is enabled
#   --skip-build-command  Pass -skip-build-command to mygo build
#   --without-jre         Bundle javagen payload without jre/ (output suffix -no-jre; uses host JDK 8+)
#   --without-javagen     Build without javagen/ (BuiltinProvider-only opt-in)
#   -h, --help            Show this help

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
# shellcheck source=packaging/scripts/lib/packaging.sh
source "$ROOT/packaging/scripts/lib/packaging.sh"
APP_SLUG="$(read_mygo_string_field "$ROOT" slug "noone")"

usage() {
  sed -n '4,21p' "$0" | sed 's/^# \{0,1\}//'
}

ARCHS_CSV="amd64,arm64"
VERSION="${RELEASE_VERSION:-$(read_mygo_version "$ROOT")}"
OUT_DIR="$ROOT/build"
JAVAGEN_DIR="$ROOT/build/javagen"
JRE_ROOT="$ROOT/build/jre"
BUILD_JRE=0
FETCH_JMODS=0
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
  platform="$(normalize_platform "linux-${raw_a}")"
  ARCHS+=("$raw_a")
  PLATFORMS+=("$platform")
  MYGO_PLATFORMS+=("linux/${raw_a}")
done

if [[ "${#ARCHS[@]}" -eq 0 ]]; then
  echo "No target Linux architectures specified." >&2
  exit 1
fi
if [[ "$WITHOUT_JRE" == "1" && "$WITHOUT_JAVAGEN" == "1" ]]; then
  echo "--without-jre and --without-javagen are mutually exclusive." >&2
  exit 1
fi
validate_release_version "$VERSION"

mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"

STAGED_RES_DIRS=()
STAGED_RES_FILES=()
TAR_STAGE=""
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
  if [[ -n "$TAR_STAGE" ]]; then
    rm -rf "$TAR_STAGE"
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
  echo "==> WARNING: --without-javagen enabled; Linux binary will only support BuiltinProvider"
elif [[ "$WITHOUT_JRE" == "1" ]]; then
  echo "==> 1. Verifying javagen payload (--without-jre lightweight variant)"
  verify_javagen_payload "$JAVAGEN_DIR"

  echo "==> 2. Staging platform-specific resources/linux-<arch>/javagen/ (payload only)"
  for i in "${!ARCHS[@]}"; do
    platform="${PLATFORMS[$i]}"
    res_target="$ROOT/resources/${platform}/javagen"
    echo "  -> $platform: $res_target (without JRE)"
    stage_javagen_payload_only "$JAVAGEN_DIR" "$res_target"
    STAGED_RES_DIRS+=("$res_target")
  done
else
  echo "==> 1. Verifying javagen payload and Linux JREs"
  verify_javagen_payload "$JAVAGEN_DIR"

  if [[ "$BUILD_JRE" == "1" ]]; then
    jre_platforms_csv="$(printf '%s\n' "${PLATFORMS[@]}" | paste -sd ',' -)"
    build_jre_args=(--platforms "$jre_platforms_csv" --out-root "$JRE_ROOT" --javagen-dir "$JAVAGEN_DIR")
    if [[ "$FETCH_JMODS" == "1" ]]; then
      build_jre_args+=(--fetch-jmods)
    fi
    "$ROOT/packaging/scripts/build-jre.sh" "${build_jre_args[@]}"
  fi

  echo "==> 2. Staging platform-specific resources/linux-<arch>/javagen/"
  for i in "${!ARCHS[@]}"; do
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
if [[ "$SKIP_BUILD_COMMAND" == "1" ]]; then
  MYGO_ARGS+=(-skip-build-command)
fi

echo "==> 3. Running go tool mygo build (${MYGO_PLATFORM_ARG}, variant=${VARIANT_SUFFIX:-standard})"
(
  cd "$ROOT"
  go tool mygo build "${MYGO_ARGS[@]}"
)

echo "==> 4. Verifying Linux desktop binaries, javagen injection, and packaging clean .tar.gz archives"
mkdir -p "$OUT_DIR/releases"
for i in "${!ARCHS[@]}"; do
  arch="${ARCHS[$i]}"
  platform="${PLATFORMS[$i]}"
  platform_dir="$BUILD_OUT_DIR/${platform}"
  bin_path="$platform_dir/${APP_SLUG}"

  # Remove mygo's auto-generated install.sh and flat archive so only clean GUI tarballs ship.
  rm -f "$platform_dir/install.sh" "$platform_dir/"*.tar.gz

  if [[ ! -f "$bin_path" ]]; then
    echo "Expected Linux executable not found: $bin_path" >&2
    exit 1
  fi
  chmod 0755 "$bin_path"

  magic="$(read_hex_bytes "$bin_path" 0 6)"
  arch_hex="$(read_hex_bytes "$bin_path" 18 2)"
  expected_arch_hex=""
  case "$arch" in
    amd64) expected_arch_hex="3e00" ;;
    arm64) expected_arch_hex="b700" ;;
  esac
  if [[ "$magic" != "7f454c460201" || "$arch_hex" != "$expected_arch_hex" ]]; then
    echo "Linux binary ELF64 header mismatch for $platform: magic=$magic, e_machine=$arch_hex (expected $expected_arch_hex)" >&2
    exit 1
  fi
  echo "  -> Verified $platform ELF64 binary ${APP_SLUG}"

  if [[ -f "$ROOT/packaging/THIRD_PARTY_NOTICES" && ! -f "$platform_dir/THIRD_PARTY_NOTICES" ]]; then
    echo "Missing THIRD_PARTY_NOTICES next to ${APP_SLUG}" >&2
    exit 1
  fi

  bundled_javagen="$platform_dir/javagen"
  if [[ "$WITHOUT_JAVAGEN" != "1" ]]; then
    if [[ ! -d "$bundled_javagen" ]]; then
      echo "Expected javagen directory not found: $bundled_javagen" >&2
      exit 1
    fi
    verify_javagen_payload "$bundled_javagen"
    if [[ "$WITHOUT_JRE" == "1" ]]; then
      if [[ -e "$bundled_javagen/jre" ]]; then
        echo "Unexpected JRE directory inside --without-jre Linux bundle: $bundled_javagen/jre" >&2
        exit 1
      fi
      echo "  -> Verified $platform javagen/ payload (without JRE) next to ${APP_SLUG}"
    else
      verify_jre_platform "$platform" "$bundled_javagen/jre"
      echo "  -> Verified $platform javagen/ next to ${APP_SLUG}"
    fi
  fi

  TAR_STAGE="$(mktemp -d "${TMPDIR:-/tmp}/noone-linux-tar-XXXXXX")"
  tar_pkg="${APP_SLUG}-${VERSION}-${platform}${VARIANT_SUFFIX}"
  tar_root="$TAR_STAGE/$tar_pkg"
  mkdir -p "$tar_root"

  cp -p "$bin_path" "$tar_root/${APP_SLUG}"
  chmod 0755 "$tar_root/${APP_SLUG}"

  (
    cd "$ROOT"
    go run ./cmd/packaging linux-assets \
      -config "$ROOT/mygo.json" \
      -bin-name "$APP_SLUG" \
      -out-dir "$tar_root"
  )
  verify_png_file "$tar_root/${APP_SLUG}.png"
  if ! grep -q "^Exec=${APP_SLUG}$" "$tar_root/${APP_SLUG}.desktop"; then
    echo "Linux desktop entry missing Exec=${APP_SLUG}: $tar_root/${APP_SLUG}.desktop" >&2
    exit 1
  fi

  if [[ -f "$ROOT/packaging/THIRD_PARTY_NOTICES" ]]; then
    cp -p "$platform_dir/THIRD_PARTY_NOTICES" "$tar_root/THIRD_PARTY_NOTICES"
  fi
  if [[ "$WITHOUT_JAVAGEN" != "1" ]]; then
    cp -Rp "$bundled_javagen" "$tar_root/javagen"
  fi

  tar_path="$OUT_DIR/releases/${tar_pkg}.tar.gz"
  rm -f "$tar_path"
  (cd "$TAR_STAGE" && COPYFILE_DISABLE=1 tar -czf "$tar_path" "$tar_pkg")

  tar_listing="$(tar -tzf "$tar_path")"
  tar_entries=(
    "${tar_pkg}/${APP_SLUG}"
    "${tar_pkg}/${APP_SLUG}.desktop"
    "${tar_pkg}/${APP_SLUG}.png"
  )
  if [[ -f "$ROOT/packaging/THIRD_PARTY_NOTICES" ]]; then
    tar_entries+=("${tar_pkg}/THIRD_PARTY_NOTICES")
  fi
  if [[ "$WITHOUT_JAVAGEN" != "1" ]]; then
    tar_entries+=(
      "${tar_pkg}/javagen/javagen-cli.jar"
      "${tar_pkg}/javagen/manifest.json"
    )
    if [[ "$WITHOUT_JRE" != "1" ]]; then
      tar_entries+=("${tar_pkg}/javagen/jre/bin/java")
    fi
  fi
  for entry in "${tar_entries[@]}"; do
    if ! printf '%s\n' "$tar_listing" | grep -qx "$entry"; then
      echo "Tar verification failed: missing $entry in $tar_path" >&2
      exit 1
    fi
  done
  if printf '%s\n' "$tar_listing" | grep -qE '(^|/)(install\.sh|\.mygo-files)$'; then
    echo "Tar verification failed: forbidden install.sh or .mygo-files found in $tar_path" >&2
    exit 1
  fi
  if [[ "$WITHOUT_JRE" == "1" ]] && printf '%s\n' "$tar_listing" | grep -q "^${tar_pkg}/javagen/jre/"; then
    echo "Tar verification failed: unexpected javagen/jre/ in no-jre archive $tar_path" >&2
    exit 1
  fi

  echo "  -> Created and verified $tar_path"
  rm -rf "$TAR_STAGE"
  TAR_STAGE=""
done

echo "==> Linux desktop build complete:"
for i in "${!ARCHS[@]}"; do
  platform="${PLATFORMS[$i]}"
  ls -lh "$OUT_DIR/releases/${APP_SLUG}-${VERSION}-${platform}${VARIANT_SUFFIX}.tar.gz"
done
