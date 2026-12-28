#!/usr/bin/env bash
set -euo pipefail

# Build minimal jlink JRE(s) for NoOne javagen-cli across host or all 5 release platforms.
#
# Usage:
#   # Build host platform JRE into build/javagen/jre (backward-compatible default):
#   ./scripts/build-jre.sh
#   ./scripts/build-jre.sh <out_jre_dir> [jmods_path]
#
#   # Batch-build all 5 platforms into build/jre/<platform>/jre (with caching):
#   ./scripts/build-jre.sh --all [--fetch-jmods] [--jmods-dir <dir>] [--out-root <dir>]
#
#   # Build specific platform(s):
#   ./scripts/build-jre.sh --platforms darwin-arm64,linux-amd64 [--fetch-jmods]
#   ./scripts/build-jre.sh --platform windows-amd64 --jmods /path/to/win-jdk/jmods --output build/jre/windows-amd64/jre
#
# Environment variables:
#   JRE_MODULES         Override comma-separated module list (skips jdeps auto-union)
#   JLINK_COMPRESS      Override jlink --compress value (default: zip-6 on JDK 21+, 2 on JDK 17-20)
#   NOONE_JMODS_DIR     Cache root for cross-platform JDK jmods (default: build/cache/jmods)
#   FETCH_JMODS=1       Download missing cross-platform Eclipse Temurin jmods via Adoptium API v3
#   JMODS_WINDOWS_AMD64 / JMODS_LINUX_AMD64 / JMODS_LINUX_ARM64 / JMODS_DARWIN_ARM64 / JMODS_DARWIN_AMD64
#                       Per-platform JDK home or jmods/ directory overrides

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=scripts/lib/packaging.sh
source "$ROOT/scripts/lib/packaging.sh"

# Complete baseline module set verified by `jdeps --multi-release 17 --ignore-missing-deps --print-module-deps`
# against javagen-cli.jar + full memshell-party-* / class-obf / server / packer runtime classpath.
DEFAULT_JRE_MODULES="java.base,java.compiler,java.desktop,java.instrument,java.logging,java.management,java.naming,java.net.http,java.prefs,java.rmi,java.scripting,java.security.jgss,java.sql,java.xml,jdk.crypto.ec,jdk.httpserver,jdk.jfr,jdk.unsupported"

usage() {
  sed -n '3,26p' "$0" | sed 's/^# \{0,1\}//'
}

MODE="legacy"
PLATFORMS_CSV=""
OUT_JRE=""
OUT_ROOT="$ROOT/build/jre"
EXPLICIT_JMODS=""
JMODS_DIR="${NOONE_JMODS_DIR:-$ROOT/build/cache/jmods}"
JAVAGEN_DIR=""
MODULES_OVERRIDE="${JRE_MODULES:-}"
USE_JDEPS=1
FETCH_JMODS="${FETCH_JMODS:-0}"
FORCE_REBUILD=0
PRINT_MODULES_ONLY=0
SYNC_HOST_JAVAGEN=0

POSITIONAL=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    --all)
      MODE="multi"
      PLATFORMS_CSV="$(printf '%s' "$NOONE_ALL_PLATFORMS" | tr ' ' ',')"
      shift
      ;;
    --platform|--platforms)
      MODE="multi"
      PLATFORMS_CSV="${2:?Missing value for $1}"
      shift 2
      ;;
    --output|-o)
      OUT_JRE="${2:?Missing value for $1}"
      shift 2
      ;;
    --out-root)
      OUT_ROOT="${2:?Missing value for $1}"
      shift 2
      ;;
    --jmods)
      EXPLICIT_JMODS="${2:?Missing value for $1}"
      shift 2
      ;;
    --jmods-dir)
      JMODS_DIR="${2:?Missing value for $1}"
      shift 2
      ;;
    --javagen-dir)
      JAVAGEN_DIR="${2:?Missing value for $1}"
      shift 2
      ;;
    --modules)
      MODULES_OVERRIDE="${2:?Missing value for $1}"
      shift 2
      ;;
    --no-jdeps)
      USE_JDEPS=0
      shift
      ;;
    --fetch-jmods)
      FETCH_JMODS=1
      shift
      ;;
    --force)
      FORCE_REBUILD=1
      shift
      ;;
    --sync-javagen)
      SYNC_HOST_JAVAGEN=1
      shift
      ;;
    --print-modules)
      PRINT_MODULES_ONLY=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    -*)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
    *)
      POSITIONAL+=("$1")
      shift
      ;;
  esac
done

if [[ "${#POSITIONAL[@]}" -gt 0 ]]; then
  if [[ "$MODE" == "multi" ]]; then
    echo "Positional arguments cannot be combined with --all / --platforms." >&2
    exit 1
  fi
  OUT_JRE="${POSITIONAL[0]}"
  if [[ "${#POSITIONAL[@]}" -ge 2 ]]; then
    EXPLICIT_JMODS="${POSITIONAL[1]}"
  fi
  if [[ "${#POSITIONAL[@]}" -gt 2 ]]; then
    echo "Too many positional arguments." >&2
    exit 1
  fi
fi

if ! command -v jlink >/dev/null 2>&1; then
  echo "jlink not found in PATH; install JDK 17+." >&2
  exit 1
fi

JLINK_VERSION="$(jlink --version 2>&1 | head -n 1 | tr -d '\r\n')"
JDK_MAJOR="$(printf '%s' "$JLINK_VERSION" | sed -E 's/^([0-9]+).*/\1/')"
if [[ -z "$JDK_MAJOR" || ! "$JDK_MAJOR" =~ ^[0-9]+$ || "$JDK_MAJOR" -lt 17 ]]; then
  echo "Unsupported JDK version '$JLINK_VERSION'; JDK 17+ is required." >&2
  exit 1
fi

if [[ -n "${JLINK_COMPRESS:-}" ]]; then
  COMPRESS_ARG="--compress=${JLINK_COMPRESS}"
elif [[ "$JDK_MAJOR" -ge 21 ]]; then
  COMPRESS_ARG="--compress=zip-6"
else
  COMPRESS_ARG="--compress=2"
fi

merge_modules_csv() {
  printf '%s\n' "$@" | tr ',' '\n' | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' -e '/^$/d' | LC_ALL=C sort -u | paste -sd ',' -
}

find_javagen_jars_dir() {
  local cand
  for cand in "$JAVAGEN_DIR" "$ROOT/build/javagen" "$ROOT/javagen-cli/build/javagen-dist"; do
    if [[ -n "$cand" && -f "$cand/javagen-cli.jar" && -d "$cand/lib" ]]; then
      if [[ "$(find "$cand/lib" -maxdepth 1 -type f -name '*.jar' | wc -l | tr -d ' ')" -gt 0 ]]; then
        printf '%s\n' "$cand"
        return 0
      fi
    fi
  done
  return 1
}

resolve_modules() {
  if [[ -n "$MODULES_OVERRIDE" ]]; then
    merge_modules_csv "$MODULES_OVERRIDE"
    return 0
  fi

  local modules="$DEFAULT_JRE_MODULES"
  if [[ "$USE_JDEPS" == "1" ]] && command -v jdeps >/dev/null 2>&1; then
    local jars_dir=""
    if jars_dir="$(find_javagen_jars_dir 2>/dev/null)"; then
      local detected
      detected="$(jdeps --multi-release "$JDK_MAJOR" --ignore-missing-deps --print-module-deps \
        "$jars_dir/javagen-cli.jar" "$jars_dir"/lib/*.jar 2>/dev/null | grep -v '^Warning:' | tail -n 1 | tr -d '\r' || true)"
      if [[ -n "$detected" ]]; then
        modules="$(merge_modules_csv "$modules" "$detected")"
      fi
    fi
  fi
  merge_modules_csv "$modules"
}

RESOLVED_MODULES="$(resolve_modules)"

if [[ "$PRINT_MODULES_ONLY" == "1" ]]; then
  printf '%s\n' "$RESOLVED_MODULES"
  exit 0
fi

HOST_PLATFORM="$(detect_host_platform)"

find_jmods_in_path() {
  local p="$1"
  if [[ -z "$p" ]]; then
    return 1
  fi
  if [[ -f "$p/java.base.jmod" ]]; then
    printf '%s\n' "$p"
    return 0
  fi
  if [[ -f "$p/jmods/java.base.jmod" ]]; then
    printf '%s\n' "$p/jmods"
    return 0
  fi
  if [[ -f "$p/Contents/Home/jmods/java.base.jmod" ]]; then
    printf '%s\n' "$p/Contents/Home/jmods"
    return 0
  fi
  return 1
}

platform_jmods_env_var() {
  local platform="$1"
  case "$platform" in
    windows-amd64) printf '%s\n' "${JMODS_WINDOWS_AMD64:-}" ;;
    linux-amd64)   printf '%s\n' "${JMODS_LINUX_AMD64:-}" ;;
    linux-arm64)   printf '%s\n' "${JMODS_LINUX_ARM64:-}" ;;
    darwin-arm64)  printf '%s\n' "${JMODS_DARWIN_ARM64:-}" ;;
    darwin-amd64)  printf '%s\n' "${JMODS_DARWIN_AMD64:-}" ;;
    *) printf '' ;;
  esac
}

host_jdk_jmods() {
  local jlink_path jlink_dir jdk_home
  if [[ -n "${JAVA_HOME:-}" ]] && find_jmods_in_path "$JAVA_HOME" >/dev/null 2>&1; then
    find_jmods_in_path "$JAVA_HOME"
    return 0
  fi
  jlink_path="$(command -v jlink)"
  if command -v python3 >/dev/null 2>&1; then
    jlink_path="$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$jlink_path" 2>/dev/null || printf '%s' "$jlink_path")"
  fi
  jlink_dir="$(dirname "$jlink_path")"
  jdk_home="$(cd "$jlink_dir/.." && pwd)"
  find_jmods_in_path "$jdk_home"
}

fetch_platform_jmods() {
  local platform="$1"
  local dest_jmods="$JMODS_DIR/jdk-${JDK_MAJOR}/${platform}/jmods"
  if [[ -f "$dest_jmods/java.base.jmod" ]]; then
    printf '%s\n' "$dest_jmods"
    return 0
  fi

  if ! command -v curl >/dev/null 2>&1; then
    echo "curl is required for --fetch-jmods." >&2
    return 1
  fi

  local api_os api_arch corretto_os corretto_arch ext
  case "$platform" in
    windows-amd64) api_os="windows"; api_arch="x64";     corretto_os="windows"; corretto_arch="x64";     ext="zip" ;;
    linux-amd64)   api_os="linux";   api_arch="x64";     corretto_os="linux";   corretto_arch="x64";     ext="tar.gz" ;;
    linux-arm64)   api_os="linux";   api_arch="aarch64"; corretto_os="linux";   corretto_arch="aarch64"; ext="tar.gz" ;;
    darwin-arm64)  api_os="mac";     api_arch="aarch64"; corretto_os="macos";   corretto_arch="aarch64"; ext="tar.gz" ;;
    darwin-amd64)  api_os="mac";     api_arch="x64";     corretto_os="macos";   corretto_arch="x64";     ext="tar.gz" ;;
    *)
      echo "Unsupported platform for --fetch-jmods: $platform" >&2
      return 1
      ;;
  esac

  local url="https://api.adoptium.net/v3/binary/latest/${JDK_MAJOR}/ga/${api_os}/${api_arch}/jdk/hotspot/normal/eclipse"
  local fallback_url="https://corretto.aws/downloads/latest/amazon-corretto-${JDK_MAJOR}-${corretto_arch}-${corretto_os}-jdk.${ext}"
  mkdir -p "$JMODS_DIR/jdk-${JDK_MAJOR}/${platform}"
  local tmp_work
  tmp_work="$(mktemp -d "$JMODS_DIR/.fetch-${platform}-XXXXXX")"

  echo "==> Downloading JDK ${JDK_MAJOR} jmods for ${platform}" >&2
  local archive="$tmp_work/jdk.${ext}"
  if ! curl -fsSL --retry 2 --retry-delay 2 -o "$archive" "$url"; then
    echo "Primary Adoptium endpoint unavailable for ${platform}; falling back to Corretto CDN ($fallback_url)" >&2
    if ! curl -fsSL --retry 3 --retry-delay 2 -o "$archive" "$fallback_url"; then
      rm -rf "$tmp_work"
      echo "Failed to download JDK ${JDK_MAJOR} for ${platform} from $url and $fallback_url" >&2
      return 1
    fi
  fi

  mkdir -p "$tmp_work/extract"
  if [[ "$ext" == "zip" ]]; then
    if command -v unzip >/dev/null 2>&1; then
      unzip -q "$archive" -d "$tmp_work/extract"
    elif command -v python3 >/dev/null 2>&1; then
      python3 -m zipfile -e "$archive" "$tmp_work/extract"
    else
      rm -rf "$tmp_work"
      echo "unzip or python3 is required to extract Windows JDK archive." >&2
      return 1
    fi
  else
    tar -xzf "$archive" -C "$tmp_work/extract"
  fi

  local found_base
  found_base="$(find "$tmp_work/extract" -type f -name 'java.base.jmod' | head -n 1 || true)"
  if [[ -z "$found_base" ]]; then
    rm -rf "$tmp_work"
    echo "Downloaded archive for ${platform} did not contain java.base.jmod." >&2
    return 1
  fi
  local found_jmods
  found_jmods="$(dirname "$found_base")"

  rm -rf "$dest_jmods"
  mv "$found_jmods" "$dest_jmods"
  rm -rf "$tmp_work"

  printf '%s\n' "$dest_jmods"
}

resolve_jmods_for_platform() {
  local platform="$1"
  local explicit="$2"
  local resolved=""

  if [[ -n "$explicit" ]]; then
    if resolved="$(find_jmods_in_path "$explicit")"; then
      printf '%s\n' "$resolved"
      return 0
    fi
    echo "Explicit jmods path does not contain java.base.jmod: $explicit" >&2
    return 1
  fi

  local env_val
  env_val="$(platform_jmods_env_var "$platform")"
  if [[ -n "$env_val" ]]; then
    if resolved="$(find_jmods_in_path "$env_val")"; then
      printf '%s\n' "$resolved"
      return 0
    fi
    echo "Platform env jmods path for $platform does not contain java.base.jmod: $env_val" >&2
    return 1
  fi

  local cand
  for cand in \
    "$JMODS_DIR/jdk-${JDK_MAJOR}/${platform}/jmods" \
    "$JMODS_DIR/jdk-${JDK_MAJOR}/${platform}" \
    "$JMODS_DIR/${platform}/jmods" \
    "$JMODS_DIR/${platform}"; do
    if resolved="$(find_jmods_in_path "$cand")"; then
      printf '%s\n' "$resolved"
      return 0
    fi
  done

  if [[ "$platform" == "$HOST_PLATFORM" ]]; then
    if resolved="$(host_jdk_jmods 2>/dev/null)"; then
      printf '%s\n' "$resolved"
      return 0
    fi
    # Host JDK without explicit jmods path: allow jlink default module-path.
    printf ''
    return 0
  fi

  if [[ "$FETCH_JMODS" == "1" ]]; then
    fetch_platform_jmods "$platform"
    return $?
  fi

  local env_name
  env_name="JMODS_$(printf '%s' "$platform" | tr 'a-z-' 'A-Z_')"
  cat >&2 <<EOF
Missing JDK ${JDK_MAJOR} jmods for target platform '${platform}'.
Provide them using any of:
  1. Place jmods at: $JMODS_DIR/jdk-${JDK_MAJOR}/${platform}/jmods/
  2. Set environment variable: ${env_name}=/path/to/jdk-${JDK_MAJOR}-${platform}/jmods
  3. Re-run with --fetch-jmods (or FETCH_JMODS=1) to download & cache Temurin JDK ${JDK_MAJOR} jmods automatically.
EOF
  return 1
}

verify_jre_modules() {
  local jre_dir="$1"
  local expected_csv="$2"
  local release_file="$jre_dir/release"
  if [[ ! -f "$release_file" ]]; then
    echo "Missing release file in $jre_dir" >&2
    return 1
  fi
  local modules_line
  modules_line="$(sed -nE 's/^MODULES="(.*)"$/\1/p' "$release_file" | head -n 1)"
  if [[ -z "$modules_line" ]]; then
    echo "Missing MODULES entry in $release_file" >&2
    return 1
  fi
  local mod
  local -a expected_mods=()
  IFS=',' read -r -a expected_mods <<< "$expected_csv"
  for mod in "${expected_mods[@]}"; do
    case " $modules_line " in
      *" $mod "*) ;;
      *)
        echo "Built JRE at $jre_dir is missing expected module '$mod' (found: $modules_line)" >&2
        return 1
        ;;
    esac
  done
  return 0
}

build_one_jre() {
  local platform="$1"
  local target_out="$2"
  local explicit_jmods="$3"
  local verify_arch="$4"

  local jmods_path
  jmods_path="$(resolve_jmods_for_platform "$platform" "$explicit_jmods")"

  local base_jmod_sig="host-default"
  if [[ -n "$jmods_path" && -f "$jmods_path/java.base.jmod" ]]; then
    base_jmod_sig="$(sha256_file "$jmods_path/java.base.jmod")"
  fi

  local cache_key
  cache_key="$(printf 'jlink=%s\nplatform=%s\nmodules=%s\ncompress=%s\njava_base_jmod=%s\n' \
    "$JLINK_VERSION" "$platform" "$RESOLVED_MODULES" "$COMPRESS_ARG" "$base_jmod_sig" | sha256_stdin)"

  local parent_dir base_name stamp_file
  parent_dir="$(dirname "$target_out")"
  base_name="$(basename "$target_out")"
  stamp_file="$parent_dir/.${base_name}.cache-key"

  if [[ "$FORCE_REBUILD" != "1" && -d "$target_out" && -f "$stamp_file" ]]; then
    local existing_key
    existing_key="$(cat "$stamp_file" 2>/dev/null || true)"
    if [[ "$existing_key" == "$cache_key" ]] && verify_jre_modules "$target_out" "$RESOLVED_MODULES" >/dev/null 2>&1; then
      if [[ "$verify_arch" != "1" ]] || verify_jre_platform "$platform" "$target_out" >/dev/null 2>&1; then
        echo "==> Cache hit for $platform ($target_out, key=${cache_key:0:12})"
        du -sh "$target_out"
        return 0
      fi
    fi
  fi

  mkdir -p "$parent_dir"
  local tmp_out="${target_out}.tmp.$$"
  rm -rf "$tmp_out"

  local jlink_args=(
    --add-modules "$RESOLVED_MODULES"
    --strip-debug
    --no-man-pages
    --no-header-files
    "$COMPRESS_ARG"
    --output "$tmp_out"
  )
  if [[ -n "$jmods_path" ]]; then
    jlink_args=(--module-path "$jmods_path" "${jlink_args[@]}")
  fi

  echo "==> Building minimal JRE for $platform via jlink $JLINK_VERSION ($COMPRESS_ARG) into $target_out"
  echo "    modules: $RESOLVED_MODULES"
  if [[ -n "$jmods_path" ]]; then
    echo "    jmods:   $jmods_path"
  fi

  if ! jlink "${jlink_args[@]}"; then
    rm -rf "$tmp_out"
    return 1
  fi

  verify_jre_modules "$tmp_out" "$RESOLVED_MODULES"
  if [[ "$verify_arch" == "1" ]]; then
    verify_jre_platform "$platform" "$tmp_out"
  fi

  rm -rf "$target_out"
  mv "$tmp_out" "$target_out"
  printf '%s\n' "$cache_key" > "$stamp_file"
  du -sh "$target_out"
}

if [[ "$MODE" == "legacy" ]]; then
  TARGET_OUT="${OUT_JRE:-$ROOT/build/javagen/jre}"
  if [[ -n "$EXPLICIT_JMODS" ]]; then
    # Custom jmods path without explicit --platform: skip host-arch assertion.
    build_one_jre "$HOST_PLATFORM" "$TARGET_OUT" "$EXPLICIT_JMODS" 0
  else
    build_one_jre "$HOST_PLATFORM" "$TARGET_OUT" "" 1
  fi
  exit 0
fi

# Multi-platform mode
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

if [[ -n "$OUT_JRE" && "${#NORMALIZED_PLATFORMS[@]}" -gt 1 ]]; then
  echo "--output can only be used with a single platform; use --out-root for multiple platforms." >&2
  exit 1
fi

if [[ -n "$EXPLICIT_JMODS" && "${#NORMALIZED_PLATFORMS[@]}" -gt 1 ]]; then
  echo "--jmods can only be used with a single platform; use --jmods-dir or JMODS_<PLATFORM> env vars." >&2
  exit 1
fi

for p in "${NORMALIZED_PLATFORMS[@]}"; do
  if [[ -n "$OUT_JRE" ]]; then
    target_dir="$OUT_JRE"
  else
    target_dir="$OUT_ROOT/$p/jre"
  fi
  build_one_jre "$p" "$target_dir" "$EXPLICIT_JMODS" 1

  if [[ "$SYNC_HOST_JAVAGEN" == "1" && "$p" == "$HOST_PLATFORM" && "$target_dir" != "$ROOT/build/javagen/jre" ]]; then
    echo "==> Syncing host JRE ($p) to $ROOT/build/javagen/jre"
    rm -rf "$ROOT/build/javagen/jre"
    mkdir -p "$ROOT/build/javagen/jre"
    cp -Rp "$target_dir/." "$ROOT/build/javagen/jre/"
  fi
done
