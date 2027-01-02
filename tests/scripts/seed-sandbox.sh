#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
# Locked runners set this for their descendant scripts only.
if [[ "${NOONE_LAB_LOCK_HELD:-0}" != "1" ]]; then
  export NOONE_LAB_LOCK_HELD=1
  exec python3 -I "$ROOT/tests/scripts/with_lab_lock.py" -- "$0" "$@"
fi
RUNTIME="$ROOT/tests/lab/runtime"

TIER0=0
for arg in "$@"; do
  if [[ "$arg" == "--tier0" ]]; then
    TIER0=1
  fi
done
if [[ -d "$RUNTIME/java8" || -d "$RUNTIME/node-esm" || -d "$RUNTIME/linux-audit" || -d "$RUNTIME/internal-php" ]]; then
  TIER0=1
fi

mkdir -p "$RUNTIME/outside" "$RUNTIME/drivers"
printf 'OUTSIDE_SECRET_DO_NOT_EXPOSE_987654\n' > "$RUNTIME/outside/secret.txt"

LANGS=(php java node dotnet)
if [[ "$TIER0" -eq 1 ]]; then
  LANGS+=(java8 node-esm linux-audit internal-php)
fi

for lang in "${LANGS[@]}"; do
  SB="$RUNTIME/$lang/sandbox"
  RO="$RUNTIME/$lang/readonly"
  mkdir -p "$SB" "$RO"
  # Clear contents IN-PLACE (never rm -rf the bind-mounted dir itself so running Docker containers keep the same inode!)
  find "$SB" -mindepth 1 -maxdepth 1 -not -name readonly_dir -exec rm -rf {} +
  find "$RO" -mindepth 1 -maxdepth 1 -exec rm -rf {} +
  mkdir -p "$SB/subdir" "$SB/many" "$SB/readonly_dir" "$SB/unicode"
  chmod 777 "$SB" "$SB/subdir" "$SB/many" "$SB/unicode"

  # Prepare read-only mount source
  printf 'immutable-config=true\n' > "$RO/locked.conf"

  # Small text file + Unicode filename sample
  printf 'Hello from NoOne lab (%s)!\nLine 2\nLine 3\n' "$lang" > "$SB/hello.txt"
  printf 'nested content for %s\n' "$lang" > "$SB/subdir/nested.txt"
  printf 'UTF-8 中文与特殊字符文件名测试 (%s)\n' "$lang" > "$SB/unicode/中文 空格 (1).txt"

  # Large >1.1 MiB text log file + >1.6 MiB binary file + PNG sample + 260 entries in /sandbox/many + SQLite sample DB
  python3 - "$SB" "$lang" <<'PY'
import os, sqlite3, struct, sys, zlib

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

# Pre-seeded SQLite 3 database matching postgres-init.sql / mysql-init.sql schema
db_path = os.path.join(sb, "noonelab.sqlite3")
if os.path.exists(db_path):
    os.unlink(db_path)
conn = sqlite3.connect(db_path)
cur = conn.cursor()
cur.executescript("""
CREATE TABLE users (
    id INTEGER PRIMARY KEY,
    email TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    label TEXT,
    big_id INTEGER NOT NULL,
    amount TEXT NOT NULL,
    payload BLOB,
    note TEXT
);
CREATE INDEX idx_users_name ON users (name);
CREATE TABLE orders (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL,
    order_no TEXT NOT NULL UNIQUE,
    total TEXT NOT NULL,
    FOREIGN KEY (user_id) REFERENCES users (id)
);
CREATE VIEW v_user_orders AS
SELECT u.id AS user_id, u.email, u.name, o.order_no, o.total
FROM users u
JOIN orders o ON o.user_id = u.id;
CREATE TABLE paging_items (
    id INTEGER PRIMARY KEY,
    code TEXT NOT NULL,
    description TEXT
);
""")
cur.executemany(
    "INSERT INTO users (id, email, name, label, big_id, amount, payload, note) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
    [
        (1, "alice@lab.local", "Alice", None, 9007199254740993, "1234567890123456789012345678.1234567890", bytes.fromhex("000102feff"), "中文🚀 café 日本語"),
        (2, "bob@lab.local", "Bob", "NULL", 9007199254740993, "-9876543210987654321098765432.0987654321", bytes.fromhex("deadbeef") * 100, "literal NULL check"),
        (3, "carol@lab.local", "Carol", "active", 42, "100.5000000000", bytes.fromhex("4e6f4f6e65"), f"third row ({lang})"),
    ],
)
cur.executemany(
    "INSERT INTO orders (id, user_id, order_no, total) VALUES (?, ?, ?, ?)",
    [
        (101, 1, "ORD-001", "199.9500"),
        (102, 2, "ORD-002", "420.0000"),
    ],
)
cur.executemany(
    "INSERT INTO paging_items (id, code, description) VALUES (?, ?, ?)",
    [(i, f"ITEM-{i:04d}", f"row {i} 中文") for i in range(1, 26)],
)
conn.commit()
conn.close()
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
mkdir -p "$RUNTIME/php/web" "$RUNTIME/java/web/WEB-INF/classes" "$RUNTIME/node/deploy" "$RUNTIME/dotnet/deploy"
cp "$ROOT/tests/lab/hosts/php/index.php" "$RUNTIME/php/web/index.php"
cp "$ROOT/tests/lab/hosts/java/index.jsp" "$RUNTIME/java/web/index.jsp"
cp "$ROOT/tests/lab/hosts/java/base64_define_class.jsp" "$RUNTIME/java/web/base64_define_class.jsp"
cp "$ROOT/tests/lab/hosts/java/application.properties" "$RUNTIME/java/web/WEB-INF/classes/application.properties"
chmod 777 "$RUNTIME/php/web" "$RUNTIME/java/web" "$RUNTIME/node/deploy" "$RUNTIME/dotnet/deploy"

if [[ "$TIER0" -eq 1 ]]; then
  mkdir -p "$RUNTIME/java8/web/META-INF" "$RUNTIME/java8/web/WEB-INF/classes" \
    "$RUNTIME/node-esm/deploy" \
    "$RUNTIME/linux-audit/web/WEB-INF/classes" \
    "$RUNTIME/internal-php/web"
  cp "$ROOT/tests/lab/hosts/java/index.jsp" "$RUNTIME/java8/web/index.jsp"
  cp "$ROOT/tests/lab/hosts/java/base64_define_class.jsp" "$RUNTIME/java8/web/base64_define_class.jsp"
  cp "$ROOT/tests/lab/hosts/java/application.properties" "$RUNTIME/java8/web/WEB-INF/classes/application.properties"
  cp "$ROOT/tests/lab/hosts/java/index.jsp" "$RUNTIME/linux-audit/web/index.jsp"
  cp "$ROOT/tests/lab/hosts/java/base64_define_class.jsp" "$RUNTIME/linux-audit/web/base64_define_class.jsp"
  cp "$ROOT/tests/lab/hosts/java/application.properties" "$RUNTIME/linux-audit/web/WEB-INF/classes/application.properties"
  cp "$ROOT/tests/lab/hosts/php/index.php" "$RUNTIME/internal-php/web/index.php"
  chmod 777 "$RUNTIME/java8/web" "$RUNTIME/node-esm/deploy" "$RUNTIME/linux-audit/web" "$RUNTIME/internal-php/web"
fi

echo "Seeded sandboxes (tier0=$TIER0) and baseline webroots in $RUNTIME"
