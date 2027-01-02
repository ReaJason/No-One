#!/usr/bin/env bash
set -euo pipefail

MIRRORS_FILE="${NOONE_CI_APT_MIRRORS_FILE:-/etc/apt/apt-mirrors.txt}"
CONF_FILE="${NOONE_CI_APT_CONF_FILE:-/etc/apt/apt.conf.d/99-noone-ci}"
STATE_DIR="${NOONE_CI_APT_STATE_DIR:-/tmp/noone-ci-apt}"
MIN_BYTES_PER_SEC="${NOONE_CI_APT_MIN_BYTES_PER_SEC:-1000000}"
PROBE_MAX_TIME="${NOONE_CI_APT_PROBE_MAX_TIME:-4}"
INSTALL_TIMEOUT="${NOONE_CI_APT_INSTALL_TIMEOUT:-240}"
MAX_ATTEMPTS="${NOONE_CI_APT_MAX_ATTEMPTS:-3}"
NOONE_APT_RETRY_SLEEP="${NOONE_APT_RETRY_SLEEP:-1}"

if [ "${NOONE_CI_APT_SUDO+x}" = "x" ]; then
  SUDO_CMD="$NOONE_CI_APT_SUDO"
elif [ "$(id -u)" -eq 0 ]; then
  SUDO_CMD=""
elif command -v sudo >/dev/null 2>&1; then
  SUDO_CMD="sudo"
else
  SUDO_CMD=""
fi

run_priv() {
  if [ -n "$SUDO_CMD" ]; then
    "$SUDO_CMD" "$@"
  else
    "$@"
  fi
}

run_with_timeout() {
  local seconds="$1"
  shift
  if command -v timeout >/dev/null 2>&1; then
    timeout "$seconds" "$@"
    return $?
  fi
  if command -v gtimeout >/dev/null 2>&1; then
    gtimeout "$seconds" "$@"
    return $?
  fi
  python3 - "$seconds" "$@" <<'PY'
import subprocess, sys
sec = float(sys.argv[1])
try:
    proc = subprocess.run(sys.argv[2:], timeout=sec)
    raise SystemExit(proc.returncode)
except subprocess.TimeoutExpired:
    raise SystemExit(124)
PY
}

run_priv_with_timeout() {
  local seconds="$1"
  shift
  if [ -n "$SUDO_CMD" ]; then
    run_with_timeout "$seconds" "$SUDO_CMD" "$@"
  else
    run_with_timeout "$seconds" "$@"
  fi
}

detect_codename() {
  if [ -n "${NOONE_CI_APT_CODENAME:-}" ]; then
    printf '%s\n' "$NOONE_CI_APT_CODENAME"
    return 0
  fi
  if [ -r /etc/os-release ]; then
    local codename
    codename="$(awk -F= '/^VERSION_CODENAME=/{gsub(/"/, "", $2); print $2; exit}' /etc/os-release)"
    if [ -n "$codename" ]; then
      printf '%s\n' "$codename"
      return 0
    fi
  fi
  printf '%s\n' "noble"
}

write_apt_conf() {
  local conf_dir
  conf_dir="$(dirname "$CONF_FILE")"
  if [ ! -d "$conf_dir" ]; then
    return 0
  fi
  local tmp_conf
  tmp_conf="$(mktemp)"
  cat >"$tmp_conf" <<'EOF'
Acquire::Retries "3";
Acquire::http::Timeout "20";
Acquire::https::Timeout "20";
Acquire::http::Pipeline-Depth "0";
EOF
  run_priv cp "$tmp_conf" "$CONF_FILE"
  run_priv chmod 0644 "$CONF_FILE"
  rm -f "$tmp_conf"
}

load_mirrors() {
  awk 'NF { sub(/\r$/, ""); print }' "$MIRRORS_FILE"
}

mirror_entry_uri() {
  local entry="$1"
  printf '%s\n' "${entry%%[[:space:]]*}"
}

write_mirrors() {
  local tmp_file
  tmp_file="$(mktemp)"
  local force_priority=0
  if [ "$MIRRORS_FILE" = "/etc/apt/apt-mirrors.txt" ]; then
    force_priority=1
  fi
  printf '%s\n' "$@" | awk -v force_prio="$force_priority" '
    NF {
      lines[++n] = $0
      for (i = 2; i <= NF; i++) {
        if ($i ~ /^priority:[0-9]+$/) {
          has_prio = 1
        }
      }
    }
    END {
      use_prio = (force_prio == 1 || has_prio == 1)
      for (idx = 1; idx <= n; idx++) {
        if (!use_prio) {
          print lines[idx]
          continue
        }
        m = split(lines[idx], parts, /[ \t]+/)
        uri = parts[1]
        extra = ""
        for (j = 2; j <= m; j++) {
          if (parts[j] != "" && parts[j] !~ /^priority:[0-9]+$/) {
            extra = extra " " parts[j]
          }
        }
        printf "%s\tpriority:%d%s\n", uri, idx, extra
      }
    }
  ' >"$tmp_file"
  run_priv cp "$tmp_file" "$MIRRORS_FILE"
  run_priv chmod 0644 "$MIRRORS_FILE"
  rm -f "$tmp_file"
}

ensure_fallback_mirrors() {
  [ -f "$MIRRORS_FILE" ] || return 0
  local fallbacks=()
  if [ "${NOONE_CI_APT_FALLBACK_MIRRORS+x}" = "x" ]; then
    local item
    for item in $NOONE_CI_APT_FALLBACK_MIRRORS; do
      fallbacks+=("$item")
    done
  elif [ "$MIRRORS_FILE" = "/etc/apt/apt-mirrors.txt" ]; then
    fallbacks=(
      "http://archive.ubuntu.com/ubuntu/"
      "https://mirrors.edge.kernel.org/ubuntu/"
    )
  fi
  [ "${#fallbacks[@]}" -gt 0 ] || return 0

  local existing=()
  local line
  while IFS= read -r line; do
    [ -n "$line" ] && existing+=("$line")
  done < <(load_mirrors)

  local changed=0
  local fb found item item_uri
  for fb in "${fallbacks[@]}"; do
    found=0
    for item in "${existing[@]}"; do
      item_uri="$(mirror_entry_uri "$item")"
      if [ "${item_uri%/}" = "${fb%/}" ]; then
        found=1
        break
      fi
    done
    if [ "$found" -eq 0 ]; then
      existing+=("$fb")
      changed=1
    fi
  done

  if [ "$changed" -eq 1 ]; then
    write_mirrors "${existing[@]}"
  fi
}

rotate_mirrors() {
  [ -f "$MIRRORS_FILE" ] || return 0
  local mirrors=()
  local line
  while IFS= read -r line; do
    [ -n "$line" ] && mirrors+=("$line")
  done < <(load_mirrors)
  if [ "${#mirrors[@]}" -lt 2 ]; then
    rm -f "$STATE_DIR/updated"
    return 0
  fi
  local rotated=("${mirrors[@]:1}" "${mirrors[0]}")
  write_mirrors "${rotated[@]}"
  rm -f "$STATE_DIR/updated"
  local primary
  primary="$(load_mirrors | head -n 1)"
  echo "Rotated APT mirror list; primary mirror is now ${primary}" >&2
}

probe_mirror_speed() {
  local mirror
  mirror="$(mirror_entry_uri "$1")"
  mirror="${mirror%/}"
  local codename="$2"
  local probe_urls=(
    "${mirror}/dists/${codename}/main/binary-amd64/Packages.xz"
    "${mirror}/ls-lR.gz"
  )
  local url out code speed speed_int rc
  for url in "${probe_urls[@]}"; do
    rc=0
    out="$(curl -sSL --range 0-2097151 --connect-timeout 3 --max-time "$PROBE_MAX_TIME" \
      -o /dev/null -w '%{http_code} %{speed_download}' "$url")" || rc=$?
    code="${out%% *}"
    speed="${out#* }"
    speed_int="${speed%%.*}"
    if [ "$code" = "404" ]; then
      continue
    fi
    if [ "$rc" -eq 0 ] && { [ "$code" = "200" ] || [ "$code" = "206" ]; } && [ -n "$speed_int" ] && [ "$speed_int" -ge "$MIN_BYTES_PER_SEC" ]; then
      echo "APT mirror probe OK: ${mirror} (${speed_int} B/s)" >&2
      return 0
    fi
    echo "APT mirror probe degraded: ${mirror} (rc=${rc}, status=${code:-none}, speed=${speed_int:-0} B/s < ${MIN_BYTES_PER_SEC} B/s)" >&2
    return 1
  done
  echo "APT mirror probe failed: ${mirror} (no probe artifact found)" >&2
  return 1
}

prepare_apt() {
  mkdir -p "$STATE_DIR"
  write_apt_conf
  if [ -f "$STATE_DIR/prepared" ]; then
    return 0
  fi
  ensure_fallback_mirrors
  if [ -f "$MIRRORS_FILE" ] && command -v curl >/dev/null 2>&1; then
    local codename
    codename="$(detect_codename)"
    local mirrors=()
    local line
    while IFS= read -r line; do
      [ -n "$line" ] && mirrors+=("$line")
    done < <(load_mirrors)
    local count="${#mirrors[@]}"
    local tried=0
    while [ "$tried" -lt "$count" ]; do
      local top
      top="$(load_mirrors | head -n 1)"
      if [ -z "$top" ]; then
        break
      fi
      if probe_mirror_speed "$top" "$codename"; then
        break
      fi
      rotate_mirrors
      tried=$((tried + 1))
    done
  fi
  touch "$STATE_DIR/prepared"
}

apt_update_if_needed() {
  local force="${1:-0}"
  if [ "${NOONE_CI_APT_SKIP_UPDATE:-0}" = "1" ]; then
    return 0
  fi
  if ! command -v apt-get >/dev/null 2>&1; then
    return 0
  fi
  if [ "$force" != "1" ] && [ -f "$STATE_DIR/updated" ]; then
    return 0
  fi
  if ! run_priv_with_timeout 120 env DEBIAN_FRONTEND=noninteractive apt-get update; then
    rm -f "$STATE_DIR/updated"
    return 1
  fi
  touch "$STATE_DIR/updated"
}

install_packages() {
  if [ "$#" -eq 0 ]; then
    echo "usage: $0 packages <pkg> [pkg...]" >&2
    return 2
  fi
  prepare_apt
  local attempt=1
  while [ "$attempt" -le "$MAX_ATTEMPTS" ]; do
    local force_update=0
    if [ "$attempt" -gt 1 ]; then
      force_update=1
    fi
    if apt_update_if_needed "$force_update" && \
      run_priv_with_timeout "$INSTALL_TIMEOUT" env DEBIAN_FRONTEND=noninteractive \
        apt-get install -y --no-install-recommends "$@"; then
      return 0
    fi
    if [ "$attempt" -eq "$MAX_ATTEMPTS" ]; then
      return 1
    fi
    echo "APT package install failed (attempt ${attempt}/${MAX_ATTEMPTS}); rotating mirror and retrying..." >&2
    rotate_mirrors
    if [ "${NOONE_APT_RETRY_SLEEP}" != "0" ]; then
      sleep "${NOONE_APT_RETRY_SLEEP}"
    fi
    attempt=$((attempt + 1))
  done
  return 1
}

run_resilient_command() {
  if [ "$#" -lt 2 ]; then
    echo "usage: $0 command <timeout_sec> <cmd> [args...]" >&2
    return 2
  fi
  local timeout_sec="$1"
  shift
  prepare_apt
  local attempt=1
  while [ "$attempt" -le "$MAX_ATTEMPTS" ]; do
    if [ "$attempt" -gt 1 ]; then
      apt_update_if_needed 1 || true
    fi
    if run_with_timeout "$timeout_sec" "$@"; then
      return 0
    fi
    if [ "$attempt" -eq "$MAX_ATTEMPTS" ]; then
      return 1
    fi
    echo "Command failed or timed out after ${timeout_sec}s (attempt ${attempt}/${MAX_ATTEMPTS}); rotating mirror and retrying..." >&2
    rotate_mirrors
    if [ "${NOONE_APT_RETRY_SLEEP}" != "0" ]; then
      sleep "${NOONE_APT_RETRY_SLEEP}"
    fi
    attempt=$((attempt + 1))
  done
  return 1
}

main() {
  local subcmd="${1:-}"
  if [ -z "$subcmd" ]; then
    echo "usage: $0 <prepare|rotate|packages|command> ..." >&2
    return 2
  fi
  shift
  case "$subcmd" in
    prepare)
      prepare_apt
      ;;
    rotate)
      mkdir -p "$STATE_DIR"
      rotate_mirrors
      ;;
    packages)
      install_packages "$@"
      ;;
    command)
      run_resilient_command "$@"
      ;;
    *)
      echo "unknown subcommand: $subcmd" >&2
      return 2
      ;;
  esac
}

main "$@"
