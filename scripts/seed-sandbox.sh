#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# Locked runners set this for their descendant scripts only.
if [[ "${NOONE_LAB_LOCK_HELD:-0}" != "1" ]]; then
  export NOONE_LAB_LOCK_HELD=1
  exec python3 -I "$ROOT/scripts/with_lab_lock.py" -- "$0" "$@"
fi
RUNTIME="$ROOT/lab/runtime"

mkdir -p "$RUNTIME/outside"
printf 'OUTSIDE_SECRET_DO_NOT_EXPOSE_987654\n' > "$RUNTIME/outside/secret.txt"

for lang in php java node dotnet; do
  SB="$RUNTIME/$lang/sandbox"
  RO="$RUNTIME/$lang/readonly"
  mkdir -p "$SB" "$RO"
  # Clear contents IN-PLACE (never rm -rf the bind-mounted dir itself so running Docker containers keep the same inode!)
  find "$SB" -mindepth 1 -maxdepth 1 -not -name readonly_dir -exec rm -rf {} +
  find "$RO" -mindepth 1 -maxdepth 1 -exec rm -rf {} +
  mkdir -p "$SB/subdir" "$SB/many" "$SB/readonly_dir"
  chmod 777 "$SB" "$SB/subdir" "$SB/many"

  # Prepare read-only mount source
  printf 'immutable-config=true\n' > "$RO/locked.conf"

  # Small text file
  printf 'Hello from NoOne lab (%s)!\nLine 2\nLine 3\n' "$lang" > "$SB/hello.txt"
  printf 'nested content for %s\n' "$lang" > "$SB/subdir/nested.txt"

  # Large >1.1 MiB text log file + >1.6 MiB binary file + PNG sample + 260 entries in /sandbox/many
  python3 - "$SB" "$lang" <<'PY'
import os, sys, struct, zlib

sb, lang = sys.argv[1], sys.argv[2]

# 260 files in /sandbox/many for B01 pagination & sorting
many = os.path.join(sb, "many")
for i in range(1, 261):
    p = os.path.join(many, f"item_{i:03d}.txt")
    with open(p, "wb") as f:
        f.write(f"file-{i:03d}-{lang}-".encode() + (b"x" * (i * 3)))

# >1.1 MiB text log file (20,000 numbered lines) for B02 bytes & lines pagination
log_path = os.path.join(sb, "large.log")
with open(log_path, "wb") as f:
    for i in range(1, 20001):
        f.write(f"2026-12-10T00:00:00Z INFO [{lang}] line={i:05d} payload=abcdefghijklmnopqrstuvwxyz0123456789\n".encode())

# Minimal valid PNG binary file for B02 binary detection
def make_png():
    sig = b"\x89PNG\r\n\x1a\n"
    def chunk(ct, data):
        return struct.pack(">I", len(data)) + ct + data + struct.pack(">I", zlib.crc32(ct + data) & 0xffffffff)
    ihdr = struct.pack(">IIBBBBB", 1, 1, 8, 2, 0, 0, 0)
    raw = zlib.compress(b"\x00\xff\x00\x00")
    return sig + chunk(b"IHDR", ihdr) + chunk(b"IDAT", raw) + chunk(b"IEND", b"")

with open(os.path.join(sb, "sample.png"), "wb") as f:
    f.write(make_png())

# >1.6 MiB deterministic binary file for B05 chunked download
bin_path = os.path.join(sb, "large.bin")
block = bytes((i * 31 + 17) & 0xff for i in range(4096))
with open(bin_path, "wb") as f:
    for _ in range(420):  # 420 * 4096 = 1,720,320 bytes (~1.64 MiB)
        f.write(block)
PY

  # Symlink inside sandbox pointing outside (for C04 symlink escape defense test)
  ln -sfn /sandbox_outside_secret.txt "$SB/escape_link"
  # Dangling symlink pointing outside (for P1 #6 unresolved symlink escape defense test)
  ln -sfn /tmp/noone_dangling_outside_target.txt "$SB/dangling_escape_link"
  # Internal symlink pointing to /sandbox/hello.txt (for P1 #7 symlink-safe delete test)
  ln -sfn /sandbox/hello.txt "$SB/link_to_hello"
  chmod -R a+rwX "$SB" || true
done

# Prepare clean web/deploy directories with baseline normal business pages
mkdir -p "$RUNTIME/php/web" "$RUNTIME/java/web" "$RUNTIME/node/deploy" "$RUNTIME/dotnet/deploy"
cp "$ROOT/lab/hosts/php/index.php" "$RUNTIME/php/web/index.php"
cp "$ROOT/lab/hosts/java/index.jsp" "$RUNTIME/java/web/index.jsp"
cp "$ROOT/lab/hosts/java/base64_define_class.jsp" "$RUNTIME/java/web/base64_define_class.jsp"
chmod 777 "$RUNTIME/php/web" "$RUNTIME/java/web" "$RUNTIME/node/deploy" "$RUNTIME/dotnet/deploy"

echo "Seeded 4-runtime sandboxes and baseline webroots in $RUNTIME"
