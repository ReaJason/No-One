#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT_DIR="${1:-$ROOT/build/javagen}"
if [[ $# -gt 1 ]]; then
  echo "用法：./packaging/scripts/build-javagen.sh [输出目录]" >&2
  exit 1
fi
CONN_CLASS="$ROOT/internal/assets/dist/NoOneConnector.class"

if [[ ! -f "$CONN_CLASS" ]]; then
  echo "缺少 $CONN_CLASS；请先运行 ./packaging/scripts/build-assets.sh。" >&2
  exit 1
fi
if ! command -v python3 >/dev/null 2>&1; then
  echo "缺少 python3，无法生成和校验 JavaGen 分发清单。" >&2
  exit 1
fi

echo "==> 1. 构建并测试 javagen-cli"
(cd "$ROOT/runtimes/javagen-cli" && ./gradlew test stageDist --console=plain)

echo "==> 2. 在独立目录生成并校验 JavaGen 产物"
python3 -I "$ROOT/packaging/scripts/javagen_distribution.py" publish "$ROOT" "$OUT_DIR"
python3 -I "$ROOT/packaging/scripts/javagen_distribution.py" verify "$OUT_DIR"
echo "==> JavaGen 已发布到 $OUT_DIR"
