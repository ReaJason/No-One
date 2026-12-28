#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$repo_root"

src_dir="$repo_root/native/helper"
out_dir="${NATIVE_HELPER_OUT_DIR:-$repo_root/internal/assets/dist/native_helper}"
mkdir -p "$out_dir"
out_dir="$(cd "$out_dir" && pwd)"
rm -f "$out_dir/SHA256SUMS.sig"
tmp_bin_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_bin_dir"' EXIT

echo "==> Building isolated native helper binaries into $out_dir"

# 1. macOS (arm64 + x86_64) via host clang (deterministic content-hashed LC_UUID via -Wl,-reproducible; macOS dyld requires LC_UUID)
if command -v clang >/dev/null 2>&1; then
  ZERO_AR_DATE=1 clang -std=c11 -O2 -Wall -Wextra -Werror -arch arm64 -Os -Wl,-dead_strip -Wl,-reproducible -frandom-seed=rt-helper-v1 \
    -o "$tmp_bin_dir/rt-helper" "$src_dir/helper_posix.c"
  mv "$tmp_bin_dir/rt-helper" "$out_dir/noone-native-helper-darwin-arm64"
  ZERO_AR_DATE=1 clang -std=c11 -O2 -Wall -Wextra -Werror -arch x86_64 -Os -Wl,-dead_strip -Wl,-reproducible -frandom-seed=rt-helper-v1 \
    -o "$tmp_bin_dir/rt-helper" "$src_dir/helper_posix.c"
  mv "$tmp_bin_dir/rt-helper" "$out_dir/noone-native-helper-darwin-x86_64"
else
  echo "clang is required to build darwin native helpers" >&2
  exit 1
fi

# 2. Windows (x86_64 + x86) via host MinGW-w64 or Docker alpine:3.20 fallback, plus Linux static musl ELF (x86_64 + aarch64)
mingw_flags=(
  -std=c11 -Os -s -Wall -Wextra -Werror
  '-Wl,--nxcompat,--dynamicbase' '-Wl,--no-insert-timestamp'
  -frandom-seed=rt-helper-v1
)
build_linux_helper() {
  local platform="$1"
  local out_name="$2"
  docker run --rm --platform "$platform" \
    -v "$src_dir:/src:ro" \
    -v "$out_dir:/out" \
    alpine:3.20 sh -eu -c "
      apk add --no-cache gcc musl-dev >/dev/null
      gcc -std=c11 -Os -s -static -Wall -Wextra -Werror -frandom-seed=rt-helper-v1 -o /out/$out_name /src/helper_posix.c
    "
}

if command -v x86_64-w64-mingw32-gcc >/dev/null 2>&1 && command -v i686-w64-mingw32-gcc >/dev/null 2>&1; then
  x86_64-w64-mingw32-gcc "${mingw_flags[@]}" -Wl,--image-base,0x170000000 \
    -o "$out_dir/noone-native-helper-windows-x86_64.exe" "$src_dir/helper_windows.c"
  i686-w64-mingw32-gcc "${mingw_flags[@]}" -Wl,--image-base,0x0f400000 \
    -o "$out_dir/noone-native-helper-windows-x86.exe" "$src_dir/helper_windows.c"
  if command -v docker >/dev/null 2>&1; then
    build_linux_helper "linux/amd64" "noone-native-helper-linux-x86_64"
    build_linux_helper "linux/arm64" "noone-native-helper-linux-aarch64"
  else
    echo "docker is required to build static musl Linux native helpers" >&2
    exit 1
  fi
elif command -v docker >/dev/null 2>&1; then
  echo "==> Host MinGW-w64 not found; cross-compiling Windows & Linux x86_64 helpers via alpine:3.20 (linux/amd64)"
  docker run --rm --platform linux/amd64 \
    -v "$src_dir:/src:ro" \
    -v "$out_dir:/out" \
    alpine:3.20 sh -eu -c "
      apk add --no-cache gcc musl-dev mingw-w64-gcc i686-mingw-w64-gcc >/dev/null
      x86_64-w64-mingw32-gcc ${mingw_flags[*]} -Wl,--image-base,0x170000000 -o /out/noone-native-helper-windows-x86_64.exe /src/helper_windows.c
      i686-w64-mingw32-gcc ${mingw_flags[*]} -Wl,--image-base,0x0f400000 -o /out/noone-native-helper-windows-x86.exe /src/helper_windows.c
      gcc -std=c11 -Os -s -static -Wall -Wextra -Werror -frandom-seed=rt-helper-v1 -o /out/noone-native-helper-linux-x86_64 /src/helper_posix.c
    "
  build_linux_helper "linux/arm64" "noone-native-helper-linux-aarch64"
else
  echo "MinGW-w64 (x86_64-w64-mingw32-gcc & i686-w64-mingw32-gcc) and docker are required to build Windows/Linux native helpers" >&2
  exit 1
fi

# 4. Deterministic SHA256SUMS + manifest.json
(
  cd "$out_dir"
  if command -v shasum >/dev/null 2>&1; then
    printf '%s\n' noone-native-helper-* | LC_ALL=C sort | xargs shasum -a 256 > SHA256SUMS
  else
    printf '%s\n' noone-native-helper-* | LC_ALL=C sort | xargs sha256sum > SHA256SUMS
  fi
)

python3 - "$out_dir" <<'PY'
import hashlib, json, pathlib, sys
out_dir = pathlib.Path(sys.argv[1])
specs = [
    ("darwin-arm64", "darwin", "arm64", 64, "noone-native-helper-darwin-arm64"),
    ("darwin-x86_64", "darwin", "x86_64", 64, "noone-native-helper-darwin-x86_64"),
    ("linux-aarch64", "linux", "aarch64", 64, "noone-native-helper-linux-aarch64"),
    ("linux-x86_64", "linux", "x86_64", 64, "noone-native-helper-linux-x86_64"),
    ("windows-x86", "windows", "x86", 32, "noone-native-helper-windows-x86.exe"),
    ("windows-x86_64", "windows", "x86_64", 64, "noone-native-helper-windows-x86_64.exe"),
]
entries = []
for pid, os_name, arch, bits, fname in specs:
    data = (out_dir / fname).read_bytes()
    entries.append({
        "platform_id": pid,
        "os": os_name,
        "arch": arch,
        "bits": bits,
        "filename": fname,
        "size": len(data),
        "sha256": hashlib.sha256(data).hexdigest(),
    })
manifest = {"schema_version": 1, "helpers": entries}
(out_dir / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
PY

if [[ -n "${NOONE_UPDATE_SIGNING_KEY:-}" ]]; then
  echo "==> Signing and self-verifying native helper SHA256SUMS"
  pub_key="${NOONE_UPDATE_PUBLIC_KEY:-}"
  if [[ -z "$pub_key" ]]; then
    pub_key="$(sed -nE 's/^[[:space:]]*(const|var)[[:space:]]+DefaultPublicKey[[:space:]]*=[[:space:]]*"([^"]+)".*/\2/p' "$repo_root/internal/update/key.go" | head -n 1)"
  fi
  if [[ -z "$pub_key" ]]; then
    echo "Unable to resolve Ed25519 public key from NOONE_UPDATE_PUBLIC_KEY or internal/update/key.go" >&2
    exit 1
  fi
  go run ./scripts/tools/packaging update-sign \
    -version "native-helper-v1" \
    -sums "$out_dir/SHA256SUMS" \
    -out "$out_dir/SHA256SUMS.sig" \
    -expected-pub "$pub_key"
  go run ./scripts/tools/packaging update-verify \
    -version "native-helper-v1" \
    -sums "$out_dir/SHA256SUMS" \
    -sig "$out_dir/SHA256SUMS.sig" \
    -pub "$pub_key"
fi

ls -lh "$out_dir"
echo "==> Native helpers built and checksummed successfully"
