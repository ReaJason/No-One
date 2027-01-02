#!/usr/bin/env bash
# Shared packaging and JRE verification helpers (Bash 3.2+ compatible).

NOONE_ALL_PLATFORMS="windows-amd64 linux-amd64 linux-arm64 darwin-arm64 darwin-amd64"

is_supported_platform() {
  local p="$1"
  case "$p" in
    windows-amd64|linux-amd64|linux-arm64|darwin-arm64|darwin-amd64)
      return 0
      ;;
    *)
      return 1
      ;;
  esac
}

normalize_platform() {
  local raw="$1"
  local normalized
  normalized="$(printf '%s' "$raw" | tr '/' '-' | tr '[:upper:]' '[:lower:]')"
  if ! is_supported_platform "$normalized"; then
    echo "Unsupported platform: '$raw' (expected one of: $NOONE_ALL_PLATFORMS)" >&2
    return 1
  fi
  printf '%s\n' "$normalized"
}

detect_host_platform() {
  local uname_s uname_m os arch
  uname_s="$(uname -s)"
  uname_m="$(uname -m)"
  case "$uname_s" in
    Darwin) os="darwin" ;;
    Linux) os="linux" ;;
    MINGW*|MSYS*|CYGWIN*) os="windows" ;;
    *)
      echo "Unsupported host OS: $uname_s" >&2
      return 1
      ;;
  esac
  case "$uname_m" in
    arm64|aarch64) arch="arm64" ;;
    x86_64|amd64) arch="amd64" ;;
    *)
      echo "Unsupported host arch: $uname_m" >&2
      return 1
      ;;
  esac
  printf '%s-%s\n' "$os" "$arch"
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
    echo "No SHA-256 tool found (expected shasum, sha256sum, or openssl)." >&2
    return 1
  fi
}

sha256_stdin() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 | awk '{print $1}'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum | awk '{print $1}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 | awk '{print $NF}'
  else
    echo "No SHA-256 tool found (expected shasum, sha256sum, or openssl)." >&2
    return 1
  fi
}

read_mygo_version() {
  local root="$1"
  local cfg="$root/mygo.json"
  local ver=""
  if [[ -f "$cfg" ]]; then
    ver="$(sed -nE 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p' "$cfg" | head -n 1)"
  fi
  if [[ -z "$ver" ]]; then
    ver="2026.12.0"
  fi
  printf '%s\n' "$ver"
}

read_mygo_string_field() {
  local root="$1"
  local key="$2"
  local fallback="${3:-}"
  local cfg="$root/mygo.json"
  local value=""
  if [[ -f "$cfg" ]]; then
    if command -v python3 >/dev/null 2>&1; then
      value="$(python3 -I - "$cfg" "$key" <<'PY'
import json, sys
try:
    with open(sys.argv[1], encoding="utf-8") as f:
        obj = json.load(f)
    v = obj.get(sys.argv[2], "")
    if isinstance(v, str):
        sys.stdout.write(v)
except Exception:
    pass
PY
)"
    else
      value="$(sed -nE "s/^[[:space:]]*\"${key}\"[[:space:]]*:[[:space:]]*\"([^\"]*)\".*/\1/p" "$cfg" | head -n 1)"
    fi
  fi
  if [[ -z "$value" ]]; then
    value="$fallback"
  fi
  printf '%s\n' "$value"
}

read_hex_bytes() {
  local file="$1"
  local offset="$2"
  local count="$3"
  od -An -tx1 -j "$offset" -N "$count" "$file" | tr -d ' \n\r\t' | tr '[:upper:]' '[:lower:]'
}

read_le32_dec() {
  local file="$1"
  local offset="$2"
  local hex b0 b1 b2 b3
  hex="$(read_hex_bytes "$file" "$offset" 4)"
  if [[ "${#hex}" -ne 8 ]]; then
    return 1
  fi
  b0="${hex:0:2}"
  b1="${hex:2:2}"
  b2="${hex:4:2}"
  b3="${hex:6:2}"
  printf '%d\n' "$(( 16#${b3}${b2}${b1}${b0} ))"
}

verify_png_file() {
  local file="$1"
  local magic
  if [[ ! -f "$file" || ! -s "$file" ]]; then
    echo "PNG file not found or empty: $file" >&2
    return 1
  fi
  magic="$(read_hex_bytes "$file" 0 8)"
  if [[ "$magic" != "89504e470d0a1a0a" ]]; then
    echo "Invalid PNG header: $file" >&2
    return 1
  fi
}

verify_windows_pe_icon() {
  local exe="$1"
  local root abs
  if [[ ! -f "$exe" ]]; then
    echo "Windows executable not found: $exe" >&2
    return 1
  fi
  root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
  abs="$(cd "$(dirname "$exe")" && pwd)/$(basename "$exe")"
  if ! (cd "$root" && go run ./cmd/packaging windows-verify "$abs"); then
    echo "Windows PE resource verification failed: $exe" >&2
    return 1
  fi
}

validate_release_version() {
  local version="$1"
  local re_ident='^[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*$'
  local re_digits='^[0-9]+$'
  local re_leading_zero='^0[0-9]+$'
  local re_git_desc='^[0-9]+-g[0-9a-f]+'
  local re_core='^([1-9][0-9]{3})\.([1-9][0-9]*)\.(0|[1-9][0-9]*)$'

  if [[ -z "$version" ]]; then
    echo "Invalid CalVer release version: '' (expected YYYY.MM.MICRO, e.g. 2026.12.0 or 2026.12.0-rc.1)" >&2
    return 1
  fi
  case "$version" in
    v*|V*)
      echo "Invalid CalVer release version: '$version' (must not include leading 'v'; expected YYYY.MM.MICRO, e.g. 2026.12.0)" >&2
      return 1
      ;;
  esac

  local core_and_pre="$version"
  local build_meta=""
  if [[ "$version" == *+* ]]; then
    core_and_pre="${version%%+*}"
    build_meta="${version#*+}"
    if [[ -z "$build_meta" || ! "$build_meta" =~ $re_ident ]]; then
      echo "Invalid CalVer release version: '$version' (invalid build metadata '+$build_meta')" >&2
      return 1
    fi
    local build_lower
    build_lower="$(printf '%s' "$build_meta" | tr '[:upper:]' '[:lower:]')"
    if [[ "$build_lower" == *dirty* ]]; then
      echo "Invalid CalVer release version: '$version' (dirty build metadata is not allowed)" >&2
      return 1
    fi
  fi

  local core="$core_and_pre"
  local pre=""
  if [[ "$core_and_pre" == *-* ]]; then
    core="${core_and_pre%%-*}"
    pre="${core_and_pre#*-}"
    if [[ -z "$pre" || ! "$pre" =~ $re_ident ]]; then
      echo "Invalid CalVer release version: '$version' (invalid prerelease suffix '-$pre')" >&2
      return 1
    fi
    local pre_lower
    pre_lower="$(printf '%s' "$pre" | tr '[:upper:]' '[:lower:]')"
    if [[ "$pre_lower" == *dirty* || "$pre" =~ $re_git_desc ]]; then
      echo "Invalid CalVer release version: '$version' (dirty or git-describe suffix is not allowed)" >&2
      return 1
    fi
    local old_ifs="$IFS"
    local id
    IFS='.'
    for id in $pre; do
      if [[ "$id" =~ $re_digits && "$id" =~ $re_leading_zero ]]; then
        IFS="$old_ifs"
        echo "Invalid CalVer release version: '$version' (numeric prerelease identifier '$id' must not have leading zeros)" >&2
        return 1
      fi
    done
    IFS="$old_ifs"
  fi

  if [[ ! "$core" =~ $re_core ]]; then
    echo "Invalid CalVer release version: '$version' (expected YYYY.MM.MICRO without leading zeros, e.g. 2026.12.0 or 2027.1.0)" >&2
    return 1
  fi

  local year="${BASH_REMATCH[1]}"
  local month="${BASH_REMATCH[2]}"
  local micro="${BASH_REMATCH[3]}"
  if (( 10#$year < 2026 || 10#$year > 9999 )); then
    echo "Invalid CalVer release version: '$version' (year $year must be in 2026..9999)" >&2
    return 1
  fi
  if (( ${#month} > 2 || 10#$month < 1 || 10#$month > 12 )); then
    echo "Invalid CalVer release version: '$version' (month $month must be in 1..12 without leading zero)" >&2
    return 1
  fi
  if (( ${#micro} > 5 || 10#$micro < 0 || 10#$micro > 65535 )); then
    echo "Invalid CalVer release version: '$version' (micro $micro must be in 0..65535)" >&2
    return 1
  fi
}

create_zip_archive() {
  local stage_parent="$1"
  local pkg_name="$2"
  local out_zip="$3"
  rm -f "$out_zip"
  if command -v zip >/dev/null 2>&1; then
    (cd "$stage_parent" && COPYFILE_DISABLE=1 zip -rq -X "$out_zip" "$pkg_name")
  elif command -v python3 >/dev/null 2>&1; then
    python3 -I - "$stage_parent" "$pkg_name" "$out_zip" <<'PY'
import os, sys, zipfile
stage_parent, pkg_name, out_zip = sys.argv[1], sys.argv[2], sys.argv[3]
src_root = os.path.join(stage_parent, pkg_name)
with zipfile.ZipFile(out_zip, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=6) as zf:
    for root, dirs, files in os.walk(src_root):
        dirs.sort()
        files.sort()
        for f in files:
            full = os.path.join(root, f)
            rel = os.path.relpath(full, stage_parent)
            zf.write(full, rel)
PY
  else
    echo "Neither zip nor python3 found; cannot create $out_zip" >&2
    return 1
  fi
}

zip_list_entries() {
  local archive="$1"
  if command -v unzip >/dev/null 2>&1; then
    unzip -tq "$archive" >/dev/null || return 1
    unzip -Z1 "$archive"
  elif command -v python3 >/dev/null 2>&1; then
    python3 -I - "$archive" <<'PY'
import sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as zf:
    if zf.testzip() is not None:
        raise SystemExit(1)
    print("\n".join(zf.namelist()))
PY
  else
    echo "Neither unzip nor python3 found; cannot inspect $archive" >&2
    return 1
  fi
}

verify_zip_entries() {
  local archive="$1"
  shift
  local listing
  if ! listing="$(zip_list_entries "$archive")"; then
    echo "ZIP archive integrity check failed: $archive" >&2
    return 1
  fi
  local entry
  for entry in "$@"; do
    if ! printf '%s\n' "$listing" | grep -qx "$entry"; then
      echo "ZIP verification failed: missing $entry in $archive" >&2
      return 1
    fi
  done
}

verify_macos_app_bundle() {
  local app_dir="$1"
  local expected_version="$2"
  local expected_identifier="$3"
  local plist="$app_dir/Contents/Info.plist"
  local icon="$app_dir/Contents/Resources/AppIcon.icns"
  local icon_name bundle_version bundle_id executable
  if [[ ! -s "$icon" ]]; then
    echo "macOS bundle icon missing: $icon" >&2
    return 1
  fi
  if [[ "$(read_hex_bytes "$icon" 0 4)" != "69636e73" ]]; then
    echo "Invalid ICNS header: $icon" >&2
    return 1
  fi
  if [[ ! -f "$plist" ]]; then
    echo "macOS Info.plist missing: $plist" >&2
    return 1
  fi
  icon_name="$(plutil -extract CFBundleIconFile raw -o - "$plist" 2>/dev/null || true)"
  if [[ "$icon_name" != "AppIcon.icns" && "$icon_name" != "AppIcon" ]]; then
    echo "macOS Info.plist CFBundleIconFile does not reference AppIcon.icns: ${icon_name:-<missing>}" >&2
    return 1
  fi
  bundle_version="$(plutil -extract CFBundleShortVersionString raw -o - "$plist" 2>/dev/null || true)"
  if [[ "$bundle_version" != "$expected_version" ]]; then
    echo "macOS Info.plist CFBundleShortVersionString is '${bundle_version:-<missing>}', expected '$expected_version'" >&2
    return 1
  fi
  bundle_id="$(plutil -extract CFBundleIdentifier raw -o - "$plist" 2>/dev/null || true)"
  if [[ -n "$expected_identifier" && "$bundle_id" != "$expected_identifier" ]]; then
    echo "macOS Info.plist CFBundleIdentifier is '${bundle_id:-<missing>}', expected '$expected_identifier'" >&2
    return 1
  fi
  executable="$(plutil -extract CFBundleExecutable raw -o - "$plist" 2>/dev/null || true)"
  if [[ -z "$executable" || ! -x "$app_dir/Contents/MacOS/$executable" ]]; then
    echo "macOS bundle executable missing or not executable: ${executable:-<missing>}" >&2
    return 1
  fi
}

# verify_jre_platform <platform> <jre_dir>
# Verifies that <jre_dir> contains a valid JRE whose bin/java[.exe] binary header
# matches the exact target OS and CPU architecture.
verify_jre_platform() {
  local platform="$1"
  local jre_dir="$2"

  if [[ ! -d "$jre_dir" ]]; then
    echo "JRE directory not found for $platform: $jre_dir" >&2
    return 1
  fi
  if [[ ! -f "$jre_dir/release" ]]; then
    echo "Invalid JRE for $platform (missing release file): $jre_dir" >&2
    return 1
  fi

  local java_bin magic arch_hex pe_off pe_sig pe_mach
  case "$platform" in
    windows-amd64)
      java_bin="$jre_dir/bin/java.exe"
      if [[ ! -f "$java_bin" ]]; then
        echo "JRE mismatch for $platform: missing $java_bin" >&2
        return 1
      fi
      magic="$(read_hex_bytes "$java_bin" 0 2)"
      if [[ "$magic" != "4d5a" ]]; then
        echo "JRE mismatch for $platform: $java_bin is not a Windows PE executable (magic=$magic)" >&2
        return 1
      fi
      pe_off="$(read_le32_dec "$java_bin" 60 || true)"
      if [[ -z "$pe_off" || "$pe_off" -le 0 ]]; then
        echo "JRE mismatch for $platform: unable to read PE header offset from $java_bin" >&2
        return 1
      fi
      pe_sig="$(read_hex_bytes "$java_bin" "$pe_off" 4)"
      pe_mach="$(read_hex_bytes "$java_bin" "$((pe_off + 4))" 2)"
      if [[ "$pe_sig" != "50450000" || "$pe_mach" != "6486" ]]; then
        echo "JRE mismatch for $platform: $java_bin is not PE32+ x86_64 (sig=$pe_sig, machine=$pe_mach)" >&2
        return 1
      fi
      ;;
    linux-amd64)
      java_bin="$jre_dir/bin/java"
      if [[ ! -f "$java_bin" || -f "$jre_dir/bin/java.exe" ]]; then
        echo "JRE mismatch for $platform: expected ELF bin/java in $jre_dir" >&2
        return 1
      fi
      magic="$(read_hex_bytes "$java_bin" 0 6)"
      arch_hex="$(read_hex_bytes "$java_bin" 18 2)"
      if [[ "$magic" != "7f454c460201" || "$arch_hex" != "3e00" ]]; then
        echo "JRE mismatch for $platform: $java_bin is not ELF64 x86_64 (magic=$magic, e_machine=$arch_hex)" >&2
        return 1
      fi
      ;;
    linux-arm64)
      java_bin="$jre_dir/bin/java"
      if [[ ! -f "$java_bin" || -f "$jre_dir/bin/java.exe" ]]; then
        echo "JRE mismatch for $platform: expected ELF bin/java in $jre_dir" >&2
        return 1
      fi
      magic="$(read_hex_bytes "$java_bin" 0 6)"
      arch_hex="$(read_hex_bytes "$java_bin" 18 2)"
      if [[ "$magic" != "7f454c460201" || "$arch_hex" != "b700" ]]; then
        echo "JRE mismatch for $platform: $java_bin is not ELF64 aarch64 (magic=$magic, e_machine=$arch_hex)" >&2
        return 1
      fi
      ;;
    darwin-arm64)
      java_bin="$jre_dir/bin/java"
      if [[ ! -f "$java_bin" || -f "$jre_dir/bin/java.exe" ]]; then
        echo "JRE mismatch for $platform: expected Mach-O bin/java in $jre_dir" >&2
        return 1
      fi
      magic="$(read_hex_bytes "$java_bin" 0 4)"
      arch_hex="$(read_hex_bytes "$java_bin" 4 4)"
      if [[ "$magic" == "cffaedfe" && "$arch_hex" == "0c000001" ]]; then
        :
      elif [[ "$magic" == "cafebabe" || "$magic" == "cafebabf" ]] && command -v lipo >/dev/null 2>&1 && lipo -archs "$java_bin" 2>/dev/null | grep -qw arm64; then
        :
      else
        echo "JRE mismatch for $platform: $java_bin is not Mach-O arm64 (magic=$magic, cputype=$arch_hex)" >&2
        return 1
      fi
      ;;
    darwin-amd64)
      java_bin="$jre_dir/bin/java"
      if [[ ! -f "$java_bin" || -f "$jre_dir/bin/java.exe" ]]; then
        echo "JRE mismatch for $platform: expected Mach-O bin/java in $jre_dir" >&2
        return 1
      fi
      magic="$(read_hex_bytes "$java_bin" 0 4)"
      arch_hex="$(read_hex_bytes "$java_bin" 4 4)"
      if [[ "$magic" == "cffaedfe" && "$arch_hex" == "07000001" ]]; then
        :
      elif [[ "$magic" == "cafebabe" || "$magic" == "cafebabf" ]] && command -v lipo >/dev/null 2>&1 && lipo -archs "$java_bin" 2>/dev/null | grep -qw x86_64; then
        :
      else
        echo "JRE mismatch for $platform: $java_bin is not Mach-O x86_64 (magic=$magic, cputype=$arch_hex)" >&2
        return 1
      fi
      ;;
    *)
      echo "Unsupported platform for JRE verification: $platform" >&2
      return 1
      ;;
  esac

  return 0
}

# resolve_platform_jre <platform> <jre_root> [fallback_javagen_dir]
# Prints the verified JRE directory path for <platform> on stdout.
resolve_platform_jre() {
  local platform="$1"
  local jre_root="$2"
  local fallback_javagen="${3:-}"
  local host_platform
  host_platform="$(detect_host_platform || true)"

  local candidate="$jre_root/$platform/jre"
  if [[ -d "$candidate" ]]; then
    verify_jre_platform "$platform" "$candidate"
    printf '%s\n' "$candidate"
    return 0
  fi

  if [[ -n "$fallback_javagen" && "$platform" == "$host_platform" && -d "$fallback_javagen/jre" ]]; then
    verify_jre_platform "$platform" "$fallback_javagen/jre"
    printf '%s\n' "$fallback_javagen/jre"
    return 0
  fi

  echo "Missing JRE for $platform (checked $candidate${fallback_javagen:+ and host fallback $fallback_javagen/jre})." >&2
  echo "Run: ./packaging/scripts/build-jre.sh --platforms $platform [--fetch-jmods]" >&2
  return 1
}

# verify_javagen_payload <javagen_src>
# macOS 与跨平台发布共用的产物校验：缺少产物或完整性校验失败直接失败。
verify_javagen_payload() {
  local src="$1"
  local script_dir root
  script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  root="$(cd "$script_dir/../../.." && pwd)"
  if ! command -v python3 >/dev/null 2>&1; then
    echo "缺少 python3，无法校验 JavaGen 发布产物。" >&2
    return 1
  fi
  python3 -I "$root/packaging/scripts/javagen_distribution.py" verify "$src"
}

# stage_javagen_payload_only <javagen_src> <dest_dir>
# Stages platform-independent javagen payload without bundling any jre/ directory.
stage_javagen_payload_only() {
  local javagen_src="$1"
  local dest_dir="$2"

  verify_javagen_payload "$javagen_src"

  rm -rf "$dest_dir"
  mkdir -p "$dest_dir/lib"

  cp -p "$javagen_src/javagen-cli.jar" "$dest_dir/javagen-cli.jar"
  cp -p "$javagen_src/manifest.json" "$dest_dir/manifest.json"
  cp -Rp "$javagen_src/lib/." "$dest_dir/lib/"

  local extra
  for extra in sbom.json NOTICE LICENSE LICENSE.txt; do
    if [[ -f "$javagen_src/$extra" ]]; then
      cp -p "$javagen_src/$extra" "$dest_dir/$extra"
    fi
  done
  if [[ -d "$javagen_src/licenses" ]]; then
    mkdir -p "$dest_dir/licenses"
    cp -Rp "$javagen_src/licenses/." "$dest_dir/licenses/"
  fi

  if [[ -e "$dest_dir/jre" ]]; then
    echo "Unexpected jre directory in payload-only javagen stage: $dest_dir/jre" >&2
    return 1
  fi
}

# stage_javagen_dir <javagen_src> <jre_dir> <platform> <dest_dir>
# Stages platform-independent javagen payload (excluding any host jre/) together with
# the verified target-platform JRE into <dest_dir>.
stage_javagen_dir() {
  local javagen_src="$1"
  local jre_dir="$2"
  local platform="$3"
  local dest_dir="$4"

  verify_jre_platform "$platform" "$jre_dir"
  stage_javagen_payload_only "$javagen_src" "$dest_dir"

  mkdir -p "$dest_dir/jre"
  cp -Rp "$jre_dir/." "$dest_dir/jre/"

  # Ensure Unix executables retain +x bits when staging non-Windows targets.
  if [[ "$platform" != windows-* ]]; then
    chmod +x "$dest_dir/jre/bin/java" 2>/dev/null || true
    if [[ -f "$dest_dir/jre/lib/jspawnhelper" ]]; then
      chmod +x "$dest_dir/jre/lib/jspawnhelper" 2>/dev/null || true
    fi
  fi

  verify_jre_platform "$platform" "$dest_dir/jre"
}
