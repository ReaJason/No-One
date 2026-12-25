#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$repo_root"

src_dir="$repo_root/native/helper"
out_dir="$repo_root/internal/assets/dist/native_helper"
mkdir -p "$out_dir"

echo "==> Building isolated native helper binaries into $out_dir"

# 1. macOS (arm64 + x86_64) via host clang
if command -v clang >/dev/null 2>&1; then
  clang -std=c11 -O2 -Wall -Wextra -Werror -arch arm64 -Os -Wl,-dead_strip \
    -o "$out_dir/noone-native-helper-darwin-arm64" "$src_dir/helper_posix.c"
  clang -std=c11 -O2 -Wall -Wextra -Werror -arch x86_64 -Os -Wl,-dead_strip \
    -o "$out_dir/noone-native-helper-darwin-x86_64" "$src_dir/helper_posix.c"
else
  echo "clang is required to build darwin native helpers" >&2
  exit 1
fi

# 2. Windows (x86_64 + x86) via MinGW-w64
if command -v x86_64-w64-mingw32-gcc >/dev/null 2>&1 && command -v i686-w64-mingw32-gcc >/dev/null 2>&1; then
  x86_64-w64-mingw32-gcc -std=c11 -Os -s -Wall -Wextra -Werror \
    -Wl,--nxcompat,--dynamicbase -o "$out_dir/noone-native-helper-windows-x86_64.exe" "$src_dir/helper_windows.c"
  i686-w64-mingw32-gcc -std=c11 -Os -s -Wall -Wextra -Werror \
    -Wl,--nxcompat,--dynamicbase -o "$out_dir/noone-native-helper-windows-x86.exe" "$src_dir/helper_windows.c"
else
  echo "MinGW-w64 (x86_64-w64-mingw32-gcc & i686-w64-mingw32-gcc) is required to build Windows native helpers" >&2
  exit 1
fi

# 3. Linux static musl ELF (x86_64 + aarch64) via Alpine docker
build_linux_helper() {
  local platform="$1"
  local out_name="$2"
  docker run --rm --platform "$platform" \
    -v "$src_dir:/src:ro" \
    -v "$out_dir:/out" \
    alpine:3.20 sh -eu -c "
      apk add --no-cache gcc musl-dev >/dev/null 2>&1
      gcc -std=c11 -Os -s -static -Wall -Wextra -Werror -o /out/$out_name /src/helper_posix.c
    "
}

if command -v docker >/dev/null 2>&1; then
  build_linux_helper "linux/amd64" "noone-native-helper-linux-x86_64"
  build_linux_helper "linux/arm64" "noone-native-helper-linux-aarch64"
else
  echo "docker is required to build static musl Linux native helpers" >&2
  exit 1
fi

# 4. Deterministic SHA256SUMS + manifest.json
(
  cd "$out_dir"
  LC_ALL=C ls -1 noone-native-helper-* | LC_ALL=C sort | xargs shasum -a 256 > SHA256SUMS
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
  echo "==> Signing native helper SHA256SUMS"
  go run ./scripts/tools/packaging update-sign \
    -version "native-helper-v1" \
    -sums "$out_dir/SHA256SUMS" \
    -out "$out_dir/SHA256SUMS.sig"
fi

ls -lh "$out_dir"
echo "==> Native helpers built and checksummed successfully"
