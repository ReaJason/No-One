#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT_DIR="${1:-$ROOT/build/javagen}"

if [[ -n "${NOONE_JAVAGEN_DIR:-}" ]]; then
  exit 0
fi

CONN_CLASS="$ROOT/internal/assets/dist/NoOneConnector.class"
if [[ ! -f "$CONN_CLASS" ]]; then
  echo "缺少 $CONN_CLASS；请先运行 just build-assets。" >&2
  exit 1
fi
if ! command -v python3 >/dev/null 2>&1; then
  echo "缺少 python3，无法校验或准备开发态 JavaGen 运行时。" >&2
  exit 1
fi

host_platform() {
  local os arch
  case "$(uname -s)" in
    Darwin) os="darwin" ;;
    Linux) os="linux" ;;
    MINGW*|MSYS*|CYGWIN*) os="windows" ;;
    *) return 1 ;;
  esac
  case "$(uname -m)" in
    arm64|aarch64) arch="arm64" ;;
    x86_64|amd64) arch="amd64" ;;
    *) return 1 ;;
  esac
  printf '%s-%s' "$os" "$arch"
}

java_exe_name() {
  case "$(uname -s)" in
    MINGW*|MSYS*|CYGWIN*) printf 'java.exe' ;;
    *) printf 'java' ;;
  esac
}

sync_host_jre_if_cached() {
  local exe
  exe="$(java_exe_name)"
  if [[ -x "$OUT_DIR/jre/bin/$exe" ]]; then
    return 0
  fi
  local plat
  plat="$(host_platform || true)"
  if [[ -n "$plat" && -x "$ROOT/build/jre/$plat/jre/bin/$exe" ]]; then
    mkdir -p "$OUT_DIR/jre"
    cp -Rp "$ROOT/build/jre/$plat/jre/." "$OUT_DIR/jre/"
  fi
}

check_java_available() {
  local exe
  exe="$(java_exe_name)"
  if [[ -x "$OUT_DIR/jre/bin/$exe" ]] && "$OUT_DIR/jre/bin/$exe" -version >/dev/null 2>&1; then
    return 0
  fi
  if [[ -n "${JAVA_HOME:-}" && -x "$JAVA_HOME/bin/$exe" ]] && "$JAVA_HOME/bin/$exe" -version >/dev/null 2>&1; then
    return 0
  fi
  if command -v "$exe" >/dev/null 2>&1 && "$exe" -version >/dev/null 2>&1; then
    return 0
  fi
  echo "未找到可用的 Java 17+ 运行时（build/javagen/jre、JAVA_HOME 或 PATH）；请安装 JDK 17 或执行 just build-jre。" >&2
  return 1
}

if ! python3 -I "$ROOT/packaging/scripts/javagen_distribution.py" check-fresh "$ROOT" "$OUT_DIR" >/dev/null 2>&1; then
  echo "==> build/javagen 缺失或已过期，正在同步开发态 JavaGen 运行时..."
  (cd "$ROOT/runtimes/javagen-cli" && ./gradlew stageDist --console=plain)
  python3 -I "$ROOT/packaging/scripts/javagen_distribution.py" publish "$ROOT" "$OUT_DIR"
  python3 -I "$ROOT/packaging/scripts/javagen_distribution.py" check-fresh "$ROOT" "$OUT_DIR" >/dev/null
fi

sync_host_jre_if_cached
check_java_available
