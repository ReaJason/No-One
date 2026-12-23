#!/usr/bin/env bash
set -euo pipefail

# Build self-contained cross-platform NoOne offline release archives
# (windows/amd64 .zip; linux/amd64, linux/arm64, darwin/arm64, darwin/amd64 .tar.gz).
#
# Each archive unpacks to:
#   noone-<version>-<os>-<arch>/
#     ├── noone (or noone.exe)      # zero-CGO binary with embedded React UI
#     ├── noone.desktop / .png                  # Linux desktop entry and icon
#     └── javagen/                  # sibling javagen runtime with MATCHING platform JRE
#
# Usage:
#   ./scripts/build-cross-platform.sh [options]
#
# Options:
#   --platforms <csv>     Comma-separated subset of platforms (default: all 5)
#   --version <ver>       Release version string (default: version in mygo.json)
#   --out-dir <dir>       Output directory for release archives (default: build/releases)
#   --javagen-dir <dir>   Staged javagen payload directory (default: build/javagen)
#   --jre-root <dir>      Root of per-platform JREs <root>/<platform>/jre (default: build/jre)
#   --build-jre           Run ./scripts/build-jre.sh for requested platforms before packaging
#   --fetch-jmods         Pass --fetch-jmods when --build-jre is enabled
#   --skip-frontend       Skip rebuilding frontend/dist (use existing build)
#   --without-jre         Bundle javagen payload without jre/ (output suffix -no-jre; uses host JDK 8+)
#   --without-javagen     Build Go-only BuiltinProvider archives without javagen/ (opt-in)
#   -h, --help            Show this help

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=scripts/lib/packaging.sh
source "$ROOT/scripts/lib/packaging.sh"

usage() {
  sed -n '4,28p' "$0" | sed 's/^# \{0,1\}//'
}

PLATFORMS_CSV="${PLATFORMS:-$(printf '%s' "$NOONE_ALL_PLATFORMS" | tr ' ' ',')}"
VERSION="${RELEASE_VERSION:-$(read_mygo_version "$ROOT")}"
GIT_COMMIT="${NOONE_GIT_COMMIT:-$(git -C "$ROOT" rev-parse --short=12 HEAD 2>/dev/null || true)}"
OUT_DIR="$ROOT/build/releases"
JAVAGEN_DIR="$ROOT/build/javagen"
JRE_ROOT="$ROOT/build/jre"
BUILD_JRE=0
FETCH_JMODS=0
SKIP_FRONTEND=0
WITHOUT_JRE=0
WITHOUT_JAVAGEN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --platforms|--platform)
      PLATFORMS_CSV="${2:?Missing value for $1}"
      shift 2
      ;;
    --version)
      VERSION="${2:?Missing value for $1}"
      shift 2
      ;;
    --out-dir)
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
    --skip-frontend)
      SKIP_FRONTEND=1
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

NORMALIZED_PLATFORMS=()
IFS=',' read -r -a RAW_PLATFORMS <<< "$PLATFORMS_CSV"
for raw_p in "${RAW_PLATFORMS[@]}"; do
  raw_p="$(printf '%s' "$raw_p" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')"
  if [[ -z "$raw_p" ]]; then
    continue
  fi
  NORMALIZED_PLATFORMS+=("$(normalize_platform "$raw_p")")
done

if [[ "${#NORMALIZED_PLATFORMS[@]}" -eq 0 ]]; then
  echo "No target platforms specified." >&2
  exit 1
fi
if [[ "$WITHOUT_JRE" == "1" && "$WITHOUT_JAVAGEN" == "1" ]]; then
  echo "--without-jre and --without-javagen are mutually exclusive." >&2
  exit 1
fi
validate_release_version "$VERSION"

EMBED_DIR="$ROOT/internal/uiassets/dist"
STAGE_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/noone-release-stage-XXXXXX")"
ACTIVE_SYSO=""

cleanup() {
  if [[ -n "$ACTIVE_SYSO" ]]; then
    rm -f "$ACTIVE_SYSO"
  fi
  rm -rf "$EMBED_DIR" "$STAGE_ROOT"
}
trap cleanup EXIT

verify_archive_entries() {
  local archive="$1"
  local pkg_name="$2"
  local bin_name="$3"
  local include_javagen="$4"
  local include_jre="$5"
  local java_rel="$6"
  shift 6
  local extra_entries=("$@")

  local listing
  case "$archive" in
    *.zip)
      if command -v unzip >/dev/null 2>&1; then
        listing="$(unzip -Z1 "$archive")"
      else
        listing="$(python3 -c 'import sys,zipfile; print("\n".join(zipfile.ZipFile(sys.argv[1]).namelist()))' "$archive")"
      fi
      ;;
    *.tar.gz)
      listing="$(tar -tzf "$archive")"
      ;;
    *)
      echo "Unknown archive type: $archive" >&2
      return 1
      ;;
  esac

  if ! printf '%s\n' "$listing" | grep -qx "${pkg_name}/${bin_name}"; then
    echo "Archive verification failed: missing ${pkg_name}/${bin_name} in $archive" >&2
    return 1
  fi
  local extra
  for extra in "${extra_entries[@]+"${extra_entries[@]}"}"; do
    if ! printf '%s\n' "$listing" | grep -qx "$extra"; then
      echo "Archive verification failed: missing $extra in $archive" >&2
      return 1
    fi
  done
  if [[ "$include_javagen" == "1" ]]; then
    local req
    for req in \
      "${pkg_name}/javagen/javagen-cli.jar" \
      "${pkg_name}/javagen/manifest.json"; do
      if ! printf '%s\n' "$listing" | grep -qx "$req"; then
        echo "Archive verification failed: missing $req in $archive" >&2
        return 1
      fi
    done
    if [[ "$include_jre" == "1" ]]; then
      if ! printf '%s\n' "$listing" | grep -qx "${pkg_name}/javagen/${java_rel}"; then
        echo "Archive verification failed: missing ${pkg_name}/javagen/${java_rel} in $archive" >&2
        return 1
      fi
    else
      if printf '%s\n' "$listing" | grep -q "^${pkg_name}/javagen/jre/"; then
        echo "Archive verification failed: unexpected ${pkg_name}/javagen/jre/ in no-jre archive $archive" >&2
        return 1
      fi
    fi
  fi
}

# Pre-flight verify javagen payload and matching target-platform JREs BEFORE compiling.
RESOLVED_JRES=()
if [[ "$WITHOUT_JAVAGEN" == "1" ]]; then
  echo "==> WARNING: --without-javagen enabled; archives will only support BuiltinProvider"
elif [[ "$WITHOUT_JRE" == "1" ]]; then
  echo "==> 1. Verifying javagen payload (--without-jre lightweight variant; host JDK 8+ required)"
  verify_javagen_payload "$JAVAGEN_DIR"
else
  echo "==> 1. Verifying javagen payload and per-platform JREs"
  verify_javagen_payload "$JAVAGEN_DIR"

  if [[ "$BUILD_JRE" == "1" ]]; then
    jre_platforms_csv="$(printf '%s\n' "${NORMALIZED_PLATFORMS[@]}" | paste -sd ',' -)"
    build_jre_args=(--platforms "$jre_platforms_csv" --out-root "$JRE_ROOT" --javagen-dir "$JAVAGEN_DIR")
    if [[ "$FETCH_JMODS" == "1" ]]; then
      build_jre_args+=(--fetch-jmods)
    fi
    "$ROOT/scripts/build-jre.sh" "${build_jre_args[@]}"
  fi

  for platform in "${NORMALIZED_PLATFORMS[@]}"; do
    resolved_jre="$(resolve_platform_jre "$platform" "$JRE_ROOT" "$JAVAGEN_DIR")"
    echo "  -> $platform JRE verified: $resolved_jre"
    RESOLVED_JRES+=("$resolved_jre")
  done
fi

if [[ "$SKIP_FRONTEND" != "1" ]]; then
  echo "==> 2. Building React frontend"
  (cd "$ROOT/frontend" && pnpm build)
else
  echo "==> 2. Skipping frontend build (--skip-frontend)"
  if [[ ! -f "$ROOT/frontend/dist/index.html" ]]; then
    echo "Missing $ROOT/frontend/dist/index.html; build frontend first or omit --skip-frontend." >&2
    exit 1
  fi
fi

echo "==> 3. Staging embedded UI assets"
rm -rf "$EMBED_DIR"
mkdir -p "$EMBED_DIR"
cp -R "$ROOT/frontend/dist/." "$EMBED_DIR/"

mkdir -p "$OUT_DIR"
# Remove legacy unbundled javagen/ directory if present in build/releases.
rm -rf "$OUT_DIR/javagen"

echo "==> 4. Cross-compiling and packaging per-platform release archives (version=$VERSION)"
BUILT_ARCHIVES=()
idx=0
for platform in "${NORMALIZED_PLATFORMS[@]}"; do
  goos="${platform%-*}"
  goarch="${platform#*-}"
  bin_name="noone"
  java_rel="jre/bin/java"
  archive_ext="tar.gz"
  if [[ "$goos" == "windows" ]]; then
    bin_name="noone.exe"
    java_rel="jre/bin/java.exe"
    archive_ext="zip"
  fi

  pkg_suffix=""
  if [[ "$WITHOUT_JRE" == "1" ]]; then
    pkg_suffix="-no-jre"
  fi
  pkg_name="noone-${VERSION}-${platform}${pkg_suffix}"
  pkg_dir="$STAGE_ROOT/$pkg_name"
  rm -rf "$pkg_dir"
  mkdir -p "$pkg_dir"

  echo "  -> Compiling $goos/$goarch ($bin_name)"
  syso_path=""
  if [[ "$goos" == "windows" ]]; then
    syso_path="$ROOT/cmd/noone-desktop/winres_windows_${goarch}.syso"
    ACTIVE_SYSO="$syso_path"
    rm -f "$syso_path"
    echo "  -> Generating Windows resources for $goarch (9-size icon set, manifest, version)"
    icons_dir="$STAGE_ROOT/windows-icons-${goarch}"
    (
      cd "$ROOT"
      go run ./scripts/tools/packaging icons \
        -config "$ROOT/mygo.json" \
        -out-dir "$icons_dir"
      go run ./scripts/tools/packaging windows-syso \
        -config "$ROOT/mygo.json" \
        -winres "$ROOT/packaging/windows/winres.json" \
        -icons-dir "$icons_dir" \
        -version "$VERSION" \
        -arch "$goarch" \
        -exe-name "$bin_name" \
        -out "$syso_path"
    )
  fi
  ldflags="-s -w -X noone/internal/buildinfo.Version=${VERSION}"
  if [[ -n "$GIT_COMMIT" ]]; then
    ldflags="${ldflags} -X noone/internal/buildinfo.Commit=${GIT_COMMIT}"
  fi
  (
    cd "$ROOT"
    CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
      go build -tags "nogui,embedui" -trimpath -ldflags="$ldflags" \
      -o "$pkg_dir/$bin_name" ./cmd/noone-desktop
  )
  if [[ -n "$syso_path" ]]; then
    rm -f "$syso_path"
    ACTIVE_SYSO=""
  fi
  if [[ "$goos" != "windows" ]]; then
    chmod +x "$pkg_dir/$bin_name"
  fi
  if [[ "$goos" == "windows" ]]; then
    verify_windows_pe_icon "$pkg_dir/$bin_name"
    echo "  -> Verified Windows PE icon, manifest, and version resources in $bin_name"
  fi
  linux_app_name=""
  if [[ "$goos" == "linux" ]]; then
    linux_app_name="$bin_name"
    (
      cd "$ROOT"
      go run ./scripts/tools/packaging linux-assets \
        -config "$ROOT/mygo.json" \
        -bin-name "$linux_app_name" \
        -out-dir "$pkg_dir"
    )
    verify_png_file "$pkg_dir/$linux_app_name.png"
    echo "  -> Staged Linux desktop entry and 512px icon ($linux_app_name.desktop, $linux_app_name.png)"
  fi

  if [[ -f "$ROOT/THIRD_PARTY_NOTICES" ]]; then
    cp -p "$ROOT/THIRD_PARTY_NOTICES" "$pkg_dir/THIRD_PARTY_NOTICES"
  fi

  include_javagen=1
  include_jre=1
  if [[ "$WITHOUT_JAVAGEN" == "1" ]]; then
    include_javagen=0
    include_jre=0
  elif [[ "$WITHOUT_JRE" == "1" ]]; then
    include_jre=0
    echo "  -> Staging $platform javagen/ payload only (--without-jre)"
    stage_javagen_payload_only "$JAVAGEN_DIR" "$pkg_dir/javagen"
  else
    target_jre="${RESOLVED_JRES[$idx]}"
    echo "  -> Staging $platform javagen/ (JRE: $target_jre)"
    stage_javagen_dir "$JAVAGEN_DIR" "$target_jre" "$platform" "$pkg_dir/javagen"
  fi

  archive_path="$OUT_DIR/${pkg_name}.${archive_ext}"
  echo "  -> Archiving $(basename "$archive_path")"
  if [[ "$archive_ext" == "zip" ]]; then
    create_zip_archive "$STAGE_ROOT" "$pkg_name" "$archive_path"
  else
    rm -f "$archive_path"
    COPYFILE_DISABLE=1 tar -czf "$archive_path" -C "$STAGE_ROOT" "$pkg_name"
  fi

  verify_extra_entries=()
  if [[ -f "$ROOT/THIRD_PARTY_NOTICES" ]]; then
    verify_extra_entries+=("${pkg_name}/THIRD_PARTY_NOTICES")
  fi
  if [[ "$goos" == "linux" ]]; then
    verify_extra_entries+=(
      "${pkg_name}/${linux_app_name}.desktop"
      "${pkg_name}/${linux_app_name}.png"
    )
  fi
  verify_archive_entries "$archive_path" "$pkg_name" "$bin_name" "$include_javagen" "$include_jre" "$java_rel" "${verify_extra_entries[@]+"${verify_extra_entries[@]}"}"
  BUILT_ARCHIVES+=("$archive_path")
  idx=$((idx + 1))
done

echo "==> 5. Writing $OUT_DIR/SHA256SUMS.txt"
SUMS_TMP="$STAGE_ROOT/SHA256SUMS.txt"
: > "$SUMS_TMP"
while IFS= read -r archive_path; do
  if [[ -f "$archive_path" ]]; then
    printf '%s  %s\n' "$(sha256_file "$archive_path")" "$(basename "$archive_path")" >> "$SUMS_TMP"
  fi
done < <(find "$OUT_DIR" -maxdepth 1 -type f \( -name 'noone-*.tar.gz' -o -name 'noone-*.zip' \) | LC_ALL=C sort)
mv "$SUMS_TMP" "$OUT_DIR/SHA256SUMS.txt"

echo "==> Built cross-platform release archives in $OUT_DIR:"
ls -lh "${BUILT_ARCHIVES[@]}" "$OUT_DIR/SHA256SUMS.txt"
cat "$OUT_DIR/SHA256SUMS.txt"
