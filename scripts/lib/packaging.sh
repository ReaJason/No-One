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
    ver="0.1.0"
  fi
  printf '%s\n' "$ver"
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
  echo "Run: ./scripts/build-jre.sh --platforms $platform [--fetch-jmods]" >&2
  return 1
}

# verify_javagen_payload <javagen_src>
# macOS 与跨平台发布共用的发布门禁：缺少产物和 pending 状态均直接失败。
verify_javagen_payload() {
  local src="$1"
  local script_dir root
  script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
  root="$(cd "$script_dir/../.." && pwd)"
  if ! command -v python3 >/dev/null 2>&1; then
    echo "缺少 python3，无法校验 JavaGen 发布产物。" >&2
    return 1
  fi
  python3 -I "$root/scripts/javagen_distribution.py" verify "$src" --release
}

# stage_javagen_dir <javagen_src> <jre_dir> <platform> <dest_dir>
# Stages platform-independent javagen payload (excluding any host jre/) together with
# the verified target-platform JRE into <dest_dir>.
stage_javagen_dir() {
  local javagen_src="$1"
  local jre_dir="$2"
  local platform="$3"
  local dest_dir="$4"

  verify_javagen_payload "$javagen_src"
  verify_jre_platform "$platform" "$jre_dir"

  rm -rf "$dest_dir"
  mkdir -p "$dest_dir/lib" "$dest_dir/jre"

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
