#!/usr/bin/env bash
set -euo pipefail

if [[ ${1:-} == -- ]]; then
  shift
fi
if [[ $# -eq 0 ]]; then
  echo "Usage: $0 [--] <command> [args...]" >&2
  exit 2
fi
if [[ "$(uname -s)" != Linux ]]; then
  echo "Desktop screenshot Xorg harness requires Linux." >&2
  exit 1
fi
if ! command -v Xorg >/dev/null 2>&1; then
  echo "Xorg is required for desktop screenshot multi-display interop." >&2
  exit 1
fi
if ! command -v xrandr >/dev/null 2>&1; then
  echo "xrandr is required for desktop screenshot multi-display interop." >&2
  exit 1
fi

xorg_sudo=0
if [[ "$(id -u)" -ne 0 ]]; then
  if ! command -v sudo >/dev/null 2>&1 || ! sudo -n true >/dev/null 2>&1; then
    echo "Starting Xorg as a non-root user requires passwordless sudo." >&2
    exit 1
  fi
  xorg_sudo=1
fi

display_num=""
for candidate in $(seq 90 199); do
  if [[ ! -e "/tmp/.X11-unix/X${candidate}" && ! -e "/tmp/.X${candidate}-lock" ]]; then
    display_num="$candidate"
    break
  fi
done
if [[ -z "$display_num" ]]; then
  echo "No free X display number found between :90 and :199." >&2
  exit 1
fi

work_dir="$(mktemp -d "${TMPDIR:-/tmp}/desktop-screenshot-xorg.XXXXXX")"
mkdir -p "$work_dir/config.d"
touch "$work_dir/xorg.log"
chmod 0666 "$work_dir/xorg.log"

cat >"$work_dir/xorg.conf" <<'EOF'
Section "ServerLayout"
  Identifier "layout"
  Screen 0 "screen0"
EndSection

Section "Device"
  Identifier "device0"
  Driver "dummy"
  VideoRam 65536
EndSection

Section "Monitor"
  Identifier "monitor0"
  HorizSync 20-200
  VertRefresh 30-120
  Modeline "2560x1080_60.00" 198.25 2560 2720 2992 3392 1080 1083 1088 1120 -hsync +vsync
EndSection

Section "Screen"
  Identifier "screen0"
  Device "device0"
  Monitor "monitor0"
  DefaultDepth 24
  SubSection "Display"
    Depth 24
    Modes "2560x1080_60.00"
  EndSubSection
EndSection
EOF

xorg_pid=""
xorg_alive() {
  if [[ "$xorg_sudo" == 1 ]]; then
    sudo -n kill -0 "$xorg_pid" >/dev/null 2>&1
  else
    kill -0 "$xorg_pid" >/dev/null 2>&1
  fi
}

dump_xorg_logs() {
  if [[ -s "$work_dir/xorg.stdout" ]]; then
    echo "Xorg stdout/stderr:" >&2
    cat "$work_dir/xorg.stdout" >&2 || sudo -n cat "$work_dir/xorg.stdout" >&2 || true
  fi
  if [[ -s "$work_dir/xorg.log" ]]; then
    echo "Xorg log:" >&2
    cat "$work_dir/xorg.log" >&2 || sudo -n cat "$work_dir/xorg.log" >&2 || true
  fi
}

cleanup() {
  local status="${1:-$?}"
  trap - EXIT
  if [[ -n "$xorg_pid" ]]; then
    if [[ "$xorg_sudo" == 1 ]]; then
      sudo -n kill "$xorg_pid" >/dev/null 2>&1 || true
    else
      kill "$xorg_pid" >/dev/null 2>&1 || true
    fi
    for _ in $(seq 1 40); do
      if ! xorg_alive; then
        break
      fi
      sleep 0.05
    done
    if xorg_alive; then
      if [[ "$xorg_sudo" == 1 ]]; then
        sudo -n kill -9 "$xorg_pid" >/dev/null 2>&1 || true
      else
        kill -9 "$xorg_pid" >/dev/null 2>&1 || true
      fi
    fi
    wait "$xorg_pid" >/dev/null 2>&1 || true
  fi
  if [[ "$xorg_sudo" == 1 ]]; then
    sudo -n rm -f "/tmp/.X11-unix/X${display_num}" "/tmp/.X${display_num}-lock" >/dev/null 2>&1 || true
  else
    rm -f "/tmp/.X11-unix/X${display_num}" "/tmp/.X${display_num}-lock" >/dev/null 2>&1 || true
  fi
  rm -rf "$work_dir"
  exit "$status"
}
trap 'cleanup $?' EXIT

xorg_args=(
  ":$display_num"
  -config "$work_dir/xorg.conf"
  -configdir "$work_dir/config.d"
  -logfile "$work_dir/xorg.log"
  -noreset
  -ac
  -nolisten tcp
)
if [[ "$xorg_sudo" == 1 ]]; then
  exec 3>"$work_dir/xorg.stdout"
  sudo -n Xorg "${xorg_args[@]}" >&3 2>&1 &
  xorg_pid=$!
  exec 3>&-
else
  Xorg "${xorg_args[@]}" >"$work_dir/xorg.stdout" 2>&1 &
  xorg_pid=$!
fi

ready=0
for _ in $(seq 1 200); do
  if DISPLAY=":$display_num" xrandr --query >/dev/null 2>&1; then
    ready=1
    break
  fi
  if ! xorg_alive; then
    break
  fi
  sleep 0.05
done
if [[ "$ready" != 1 ]]; then
  dump_xorg_logs
  echo "Xorg did not become ready on display :$display_num." >&2
  exit 1
fi

output_name="$(
  DISPLAY=":$display_num" xrandr --query 2>/dev/null |
    awk '/ connected/ { print $1; exit }'
)"
output_name="${output_name:-DUMMY0}"

export DISPLAY=":$display_num"
xrandr --setmonitor main 1280/338x1080/285+0+0 "$output_name"
xrandr --setmonitor neg 1280/338x1080/285+-1280+0 none
export DESKTOP_SCREENSHOT_EXPECT_DUAL_DISPLAY=1
export DESKTOP_SCREENSHOT_ALLOW_TOPOLOGY_MUTATION=1
export DESKTOP_SCREENSHOT_XRANDR_OUTPUT="$output_name"

status=0
"$@" || status=$?
cleanup "$status"
