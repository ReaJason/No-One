#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$repo_root"

if [[ ${1:-} != --skip-build && $# -gt 0 ]]; then
  echo "Usage: $0 [--skip-build]" >&2
  exit 2
fi
if [[ ${1:-} != --skip-build ]]; then
  echo 'Using checked-in connector/plugin artifacts; run just build-assets separately after source changes.' >&2
fi

if ! command -v go >/dev/null; then
  echo 'Go is required.' >&2
  exit 1
fi

jdk8_bin=""
java_major_version() {
  local output="$1"
  local raw
  raw="$(printf '%s\n' "$output" | sed -nE 's/.*version "([^"]+)".*/\1/p' | head -n 1)"
  if [[ -z "$raw" ]]; then
    raw="$(printf '%s\n' "$output" | sed -nE 's/^[^0-9]*([0-9][0-9.]*).*$/\1/p' | head -n 1)"
  fi
  if [[ "$raw" =~ ^1\.([0-9]+) ]]; then
    printf '%s' "${BASH_REMATCH[1]}"
  elif [[ "$raw" =~ ^([0-9]+) ]]; then
    printf '%s' "${BASH_REMATCH[1]}"
  fi
}

java_pair_major_versions() {
  local bin_dir="$1"
  local java_output javac_output java_major javac_major
  if [[ -z "$bin_dir" || ! -x "$bin_dir/java" || ! -x "$bin_dir/javac" ]]; then
    return 1
  fi
  java_output="$("$bin_dir/java" -version 2>&1 || true)"
  javac_output="$("$bin_dir/javac" -version 2>&1 || true)"
  java_major="$(java_major_version "$java_output")"
  javac_major="$(java_major_version "$javac_output")"
  if [[ ! "$java_major" =~ ^[0-9]+$ || "$java_major" != "$javac_major" ]]; then
    return 1
  fi
  printf '%s' "$java_major"
}

valid_jdk8_dir() {
  local bin_dir="$1"
  local major
  major="$(java_pair_major_versions "$bin_dir")" || return 1
  [[ "$major" == "8" ]]
}

valid_modern_jdk_dir() {
  local bin_dir="$1"
  local major
  major="$(java_pair_major_versions "$bin_dir")" || return 1
  [[ "$major" -gt 8 ]]
}

normalize_dir() {
  local dir="$1"
  if [[ -z "$dir" || ! -d "$dir" ]]; then
    return 1
  fi
  cd "$dir" && pwd
}

if [[ -n "${JDK8_HOME:-}" ]]; then
  jdk8_candidate="$(normalize_dir "${JDK8_HOME}/bin" || true)"
  if valid_jdk8_dir "$jdk8_candidate"; then
    jdk8_bin="$jdk8_candidate"
  fi
fi
if [[ -z "$jdk8_bin" && -x /usr/libexec/java_home ]]; then
  jdk8="$(/usr/libexec/java_home -v 1.8 2>/dev/null || true)"
  if [[ -n "$jdk8" ]]; then
    jdk8_candidate="$(normalize_dir "${jdk8}/bin" || true)"
    if valid_jdk8_dir "$jdk8_candidate"; then
      jdk8_bin="$jdk8_candidate"
    fi
  fi
fi

modern_jdk_bin=""
modern_candidates=()
if [[ -n "${MODERN_JAVA:-}" ]]; then
  modern_java_candidate_dir="$(normalize_dir "$(dirname "$MODERN_JAVA")" || true)"
  if [[ -n "$modern_java_candidate_dir" ]]; then
    modern_candidates+=("$modern_java_candidate_dir")
  fi
fi
if [[ -n "${JAVA_HOME:-}" ]]; then
  java_home_candidate_dir="$(normalize_dir "${JAVA_HOME}/bin" || true)"
  if [[ -n "$java_home_candidate_dir" ]]; then
    modern_candidates+=("$java_home_candidate_dir")
  fi
fi
path_java="$(command -v java || true)"
if [[ -n "$path_java" ]]; then
  path_java_candidate_dir="$(normalize_dir "$(dirname "$path_java")" || true)"
  if [[ -n "$path_java_candidate_dir" ]]; then
    modern_candidates+=("$path_java_candidate_dir")
  fi
fi
for candidate in "${modern_candidates[@]}"; do
  if valid_modern_jdk_dir "$candidate"; then
    modern_jdk_bin="$candidate"
    break
  fi
done

modern_java=""
modern_javac=""
if [[ -n "$modern_jdk_bin" ]]; then
  modern_java="${modern_jdk_bin}/java"
  modern_javac="${modern_jdk_bin}/javac"
fi

base_java=""
base_javac=""
if [[ -n "$jdk8_bin" ]]; then
  base_java="${jdk8_bin}/java"
  base_javac="${jdk8_bin}/javac"
elif [[ -n "$modern_jdk_bin" ]]; then
  base_java="$modern_java"
  base_javac="$modern_javac"
fi

work_dir="$repo_root/.interop-work"
rm -rf "$work_dir"
mkdir -p "$work_dir/test-plugins" "$work_dir/testdata" "$work_dir/java-harness" \
  "$work_dir/java-v1" "$work_dir/java-v2" "$work_dir/java-fault" \
  "$work_dir/java-target" "$work_dir/java-screenshot-logs"
fixture_pid=""
pids=()
cleanup_interop() {
  local pid
  if [[ ${#pids[@]} -gt 0 ]]; then
    for pid in "${pids[@]}"; do
      kill "$pid" >/dev/null 2>&1 || true
      wait "$pid" >/dev/null 2>&1 || true
    done
  fi
  rm -rf "$work_dir"
}
trap cleanup_interop EXIT

export APP_ENV="lab-isolated"
export TEST_DB_SECRET="super-secret-password-999"
export NOONE_INTEROP_WORK_DIR="$work_dir"
export NOONE_STRICT_INTEROP="1"
export NOONE_NET_FIXTURE_CONFIG="$work_dir/net_fixture.json"
unset DESKTOP_SCREENSHOT_JAVA_PSK_HEX DESKTOP_SCREENSHOT_JAVA_HEADLESS_READY \
  DESKTOP_SCREENSHOT_JAVA_CROPPED_READY DESKTOP_SCREENSHOT_JAVA_GRAPHICAL_READY \
  DESKTOP_SCREENSHOT_JAVA_HEADER_READY DESKTOP_SCREENSHOT_JAVA_COOKIE_READY 2>/dev/null || true

http_download_artifacts=(
  internal/assets/dist/plugins/HttpDownloadPlugin.class
  internal/assets/dist/plugins/HttpDownloadPlugin.dll
  internal/assets/dist/plugins/HttpDownloadPlugin_net8.dll
  internal/assets/dist/plugins/http_download.js
  internal/assets/dist/plugins/http_download.php
)
for artifact in "${http_download_artifacts[@]}"; do
  if [[ ! -s "$artifact" ]]; then
    echo "Missing HTTP download interop artifact: $artifact" >&2
    exit 1
  fi
done

"${GO_BIN:-go}" build -o "$work_dir/net-fixture" ./tests/interop/netfixturecmd
"$work_dir/net-fixture" -config "$work_dir/net_fixture.json" >"$work_dir/net-fixture.log" 2>&1 &
fixture_pid=$!
pids=("$fixture_pid")
for _ in $(seq 1 100); do
  if [[ -s "$work_dir/net_fixture.json" ]]; then
    break
  fi
  if ! kill -0 "$fixture_pid" >/dev/null 2>&1; then
    cat "$work_dir/net-fixture.log" >&2 || true
    echo 'Network fixture failed to start.' >&2
    exit 1
  fi
  sleep 0.05
done
if [[ ! -s "$work_dir/net_fixture.json" ]]; then
  cat "$work_dir/net-fixture.log" >&2 || true
  echo 'Network fixture did not publish config.' >&2
  exit 1
fi

go_interop_test() {
  "${GO_BIN:-go}" test -tags interop -v -count=1 "$@" ./tests/interop/...
}

go_interop_test -skip '^TestVerify'
"${GO_BIN:-go}" test -v -count=1 ./internal/comm/ntlv/... ./internal/comm/envelope/... ./internal/comm/session/... ./internal/comm/carrier/...

if [[ -n "$jdk8_bin" && -x "${jdk8_bin}/javac" && -x "${jdk8_bin}/java" ]]; then
  "$base_javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-v1" tests/interop/java/plugins/v1/KvEchoPlugin.java
  "$base_javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-v2" tests/interop/java/plugins/v2/KvEchoPlugin.java
  "$base_javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-fault" \
    tests/interop/java/plugins/FaultThrowPlugin.java \
    tests/interop/java/plugins/FaultBadAbiPlugin.java
  "$base_javac" -g:none -source 1.8 -target 1.8 -d "$work_dir/java-target" \
    tests/interop/java/DesktopScreenshotTarget.java
  mv "$work_dir/java-v1/KvEchoPlugin.class" "$work_dir/test-plugins/KvEchoV1.class"
  mv "$work_dir/java-v2/KvEchoPlugin.class" "$work_dir/test-plugins/KvEchoV2.class"
  mv "$work_dir/java-fault/FaultThrowPlugin.class" "$work_dir/test-plugins/FaultThrowPlugin.class"
  mv "$work_dir/java-fault/FaultBadAbiPlugin.class" "$work_dir/test-plugins/FaultBadAbiPlugin.class"

  "$base_javac" -cp internal/assets/dist -d "$work_dir/java-harness" \
    tests/interop/java/SingleClassHarness.java \
    tests/interop/java/VectorsHarness.java \
    tests/interop/java/PluginHarness.java \
    tests/interop/java/JavaContainerSplitHarness.java
  mkdir -p "$work_dir/java-integration"
  "$base_javac" -cp internal/assets/dist -d "$work_dir/java-integration" tests/interop/java/NNEP2IntegrationHarness.java
  "$base_java" -cp "$work_dir/java-harness" VectorsHarness \
    internal/assets/dist/NoOneConnector.class "$work_dir/testdata/vectors.json"
  "$base_java" -cp "$work_dir/java-harness" SingleClassHarness \
    internal/assets/dist/NoOneConnector.class "$work_dir/testdata/vectors.json" "$work_dir/testdata/out_java8.json"
  go_interop_test -run '^TestVerifyJava8Interop$'
  "$base_java" -cp "$work_dir/java-harness:internal/assets/dist:internal/assets/dist/plugins" PluginHarness \
    internal/assets/dist/NoOneConnector.class "$work_dir/test-plugins/KvEchoV1.class" \
    internal/assets/dist/plugins/FsManagerPlugin.class internal/assets/dist/plugins/CmdExecPlugin.class \
    internal/assets/dist/plugins/DiagSysInfoPlugin.class "$work_dir/java-plugin-map.bin" \
    internal/assets/dist/plugins/PortScanPlugin.class internal/assets/dist/plugins/ProcNetPlugin.class \
    internal/assets/dist/plugins/HttpRepeaterPlugin.class \
    internal/assets/dist/plugins/JavaContainerProbePlugin.class \
    internal/assets/dist/plugins/ArchivePackPlugin.class \
    internal/assets/dist/plugins/MemoryDumpPlugin.class \
    internal/assets/dist/plugins/BytecodeLoaderPlugin.class \
    internal/assets/dist/plugins/ShiroKeyPlugin.class \
    internal/assets/dist/plugins/DbManagerPlugin.class \
    internal/assets/dist/plugins/DbInspectorPlugin.class \
    internal/assets/dist/plugins/ReconPlugin.class \
    internal/assets/dist/plugins/DesktopScreenshotPlugin.class \
    internal/assets/dist/plugins/JavaInspectorProbePlugin.class \
    internal/assets/dist/plugins/LinuxPrivAuditPlugin.class
  "$base_java" -cp "$work_dir/java-harness" JavaContainerSplitHarness \
    internal/assets/dist/plugins "$work_dir/jc-split-j8"
  java_os_suffix="unix"
  if [[ "$(uname -s)" == "Linux" ]]; then
    java_os_suffix="linux"
  fi
  "$base_java" -cp "$work_dir/java-harness:internal/assets/dist" PluginHarness \
    internal/assets/dist/NoOneConnector.class "$work_dir/test-plugins/KvEchoV1.class" \
    internal/assets/dist/plugins/FsManagerPlugin_j8_unix.class internal/assets/dist/plugins/CmdExecPlugin_j8_unix.class \
    internal/assets/dist/plugins/DiagSysInfoPlugin.class "$work_dir/java-plugin-map-j8.bin" \
    internal/assets/dist/plugins/PortScanPlugin.class "internal/assets/dist/plugins/ProcNetPlugin_j8_${java_os_suffix}.class" \
    internal/assets/dist/plugins/HttpRepeaterPlugin_j8.class \
    internal/assets/dist/plugins/JavaContainerProbePlugin.class \
    internal/assets/dist/plugins/ArchivePackPlugin.class \
    internal/assets/dist/plugins/MemoryDumpPlugin.class \
    internal/assets/dist/plugins/BytecodeLoaderPlugin.class \
    internal/assets/dist/plugins/ShiroKeyPlugin.class \
    internal/assets/dist/plugins/DbManagerPlugin.class \
    internal/assets/dist/plugins/DbInspectorPlugin.class \
    internal/assets/dist/plugins/ReconPlugin.class \
    internal/assets/dist/plugins/DesktopScreenshotPlugin.class \
    internal/assets/dist/plugins/JavaInspectorProbePlugin.class \
    internal/assets/dist/plugins/LinuxPrivAuditPlugin.class
  "$base_java" -cp "$work_dir/java-integration:internal/assets/dist" NNEP2IntegrationHarness \
    "$work_dir/testdata/vectors.json" "$work_dir/java-stream.bin" "$work_dir/testdata/java_stream_frames.hex"

  if [[ -n "$modern_java" && -x "$modern_java" && "$modern_java" != "$base_java" ]]; then
    "$modern_java" -cp "$work_dir/java-harness" SingleClassHarness \
      internal/assets/dist/NoOneConnector.class "$work_dir/testdata/vectors.json" "$work_dir/testdata/out_java27.json"
    go_interop_test -run '^TestVerifyJava27Interop$'
    "$modern_java" -cp "$work_dir/java-harness:internal/assets/dist" PluginHarness \
      internal/assets/dist/NoOneConnector.class "$work_dir/test-plugins/KvEchoV1.class" \
      internal/assets/dist/plugins/FsManagerPlugin_j8_unix.class internal/assets/dist/plugins/CmdExecPlugin_j11_unix.class \
      internal/assets/dist/plugins/DiagSysInfoPlugin.class "$work_dir/java-plugin-map-j11.bin" \
      internal/assets/dist/plugins/PortScanPlugin.class "internal/assets/dist/plugins/ProcNetPlugin_j11_${java_os_suffix}.class" \
      internal/assets/dist/plugins/HttpRepeaterPlugin_j8.class \
      internal/assets/dist/plugins/JavaContainerProbePlugin.class \
      internal/assets/dist/plugins/ArchivePackPlugin.class \
      internal/assets/dist/plugins/MemoryDumpPlugin.class \
      internal/assets/dist/plugins/BytecodeLoaderPlugin.class \
      internal/assets/dist/plugins/ShiroKeyPlugin.class \
      internal/assets/dist/plugins/DbManagerPlugin.class \
      internal/assets/dist/plugins/DbInspectorPlugin.class \
      internal/assets/dist/plugins/ReconPlugin.class \
      internal/assets/dist/plugins/DesktopScreenshotPlugin.class \
      internal/assets/dist/plugins/JavaInspectorProbePlugin.class \
      internal/assets/dist/plugins/LinuxPrivAuditPlugin.class
    "$modern_java" -cp "$work_dir/java-harness" JavaContainerSplitHarness \
      internal/assets/dist/plugins "$work_dir/jc-split-modern"
  fi
elif [[ -n "$base_javac" && -x "$base_javac" && -n "$base_java" && -x "$base_java" ]]; then
  "$base_javac" -g:none -source 1.8 -target 1.8 -d "$work_dir/java-target" \
    tests/interop/java/DesktopScreenshotTarget.java
  echo 'JDK 8 unavailable; skipped Java 1.5 harness execution and used modern JDK for desktop screenshot target.' >&2
else
  echo 'No usable JDK available; skipped Java harness and desktop screenshot target execution.' >&2
fi

wait_for_desktop_ready() {
  local ready_file="$1"
  local pid="$2"
  local log_file="$3"
  local label="$4"
  for _ in $(seq 1 300); do
    if [[ -s "$ready_file" ]]; then
      return 0
    fi
    if ! kill -0 "$pid" >/dev/null 2>&1; then
      cat "$log_file" >&2 || true
      echo "Desktop screenshot $label target exited before publishing readiness." >&2
      exit 1
    fi
    sleep 0.05
  done
  cat "$log_file" >&2 || true
  echo "Desktop screenshot $label target did not publish readiness." >&2
  exit 1
}

start_desktop_target() {
  local java_bin="$1"
  local label="$2"
  local ready_file="$3"
  local log_file="$4"
  local headless_mode="$5"
  local connector_class="$6"
  local plugin_class="$7"
  local psk_hex="$8"
  local response_carrier="${9:-}"
  local response_encoding="${10:-}"
  local response_field="${11:-}"
  local response_content_type="${12:-}"
  local pid
  local -a command
  command=("$java_bin")
  if [[ "$headless_mode" == "headless" ]]; then
    command+=("-Djava.awt.headless=true")
  elif [[ "$headless_mode" == "graphical" ]]; then
    command+=("-Djava.awt.headless=false")
  fi
  command+=(
    "-cp" "$work_dir/java-target" "DesktopScreenshotTarget"
    "$connector_class" "$plugin_class" "$psk_hex" "$ready_file"
  )
  if [[ -n "$response_carrier" ]]; then
    command+=("$response_carrier" "$response_encoding" "$response_field" "$response_content_type")
  fi
  "${command[@]}" >"$log_file" 2>&1 &
  pid=$!
  pids+=("$pid")
  wait_for_desktop_ready "$ready_file" "$pid" "$log_file" "$label"
}

build_desktop_cropped_jre() {
  local jlink_bin="$1"
  local output_dir="$2"
  local version major compress
  version="$("$jlink_bin" --version 2>&1 | head -n 1 | tr -d '\r\n')"
  major="$(printf '%s' "$version" | sed -E 's/^([0-9]+).*/\1/')"
  compress="2"
  if [[ "$major" =~ ^[0-9]+$ && "$major" -ge 21 ]]; then
    compress="zip-6"
  fi
  if "$jlink_bin" --add-modules java.base,jdk.httpserver --output "$output_dir" \
    --strip-debug --no-man-pages --no-header-files "--compress=$compress"; then
    return 0
  fi
  rm -rf "$output_dir"
  if [[ "$compress" != "2" ]] && "$jlink_bin" --add-modules java.base,jdk.httpserver \
    --output "$output_dir" --strip-debug --no-man-pages --no-header-files --compress=2; then
    return 0
  fi
  rm -rf "$output_dir"
  "$jlink_bin" --add-modules java.base,jdk.httpserver --output "$output_dir" \
    --strip-debug --no-man-pages --no-header-files
}

desktop_target_compiled=0
if [[ -f "$work_dir/java-target/DesktopScreenshotTarget.class" ]]; then
  desktop_target_compiled=1
fi
if [[ "$desktop_target_compiled" == "1" && -n "$base_java" && -x "$base_java" ]]; then
  desktop_connector_class="internal/assets/dist/NoOneConnector.class"
  desktop_plugin_class="internal/assets/dist/plugins/DesktopScreenshotPlugin.class"
  desktop_psk_hex="a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
  desktop_headless_ready="$work_dir/desktop-headless.ready"
  desktop_cropped_ready="$work_dir/desktop-cropped.ready"
  desktop_graphical_ready="$work_dir/desktop-graphical.ready"
  desktop_graphical_header_ready="$work_dir/desktop-graphical-header.ready"
  desktop_graphical_cookie_ready="$work_dir/desktop-graphical-cookie.ready"
  desktop_pids=()

  start_desktop_target "$base_java" "headless" "$desktop_headless_ready" \
    "$work_dir/java-screenshot-logs/headless.log" "headless" \
    "$desktop_connector_class" "$desktop_plugin_class" "$desktop_psk_hex"

  jlink_bin=""
  jlink_jdk_bin=""
  if [[ -n "$modern_jdk_bin" ]]; then
    jlink_jdk_bin="$modern_jdk_bin"
  elif [[ -n "$base_java" ]]; then
    jlink_jdk_bin="$(normalize_dir "$(dirname "$base_java")" || true)"
  fi
  if [[ -n "$jlink_jdk_bin" && -x "${jlink_jdk_bin}/jlink" ]]; then
    jlink_bin="${jlink_jdk_bin}/jlink"
  fi
  if [[ -n "$jlink_bin" && -x "$jlink_bin" ]]; then
    desktop_cropped_jre="$work_dir/java-screenshot-jre"
    if build_desktop_cropped_jre "$jlink_bin" "$desktop_cropped_jre"; then
      start_desktop_target "$desktop_cropped_jre/bin/java" "cropped" "$desktop_cropped_ready" \
        "$work_dir/java-screenshot-logs/cropped.log" "none" \
        "$desktop_connector_class" "$desktop_plugin_class" "$desktop_psk_hex"
    else
      echo 'jlink failed; skipped cropped JRE desktop screenshot target.' >&2
    fi
  else
    echo 'jlink unavailable; skipped cropped JRE desktop screenshot target.' >&2
  fi

  desktop_graphical_java=""
  if [[ ${DESKTOP_SCREENSHOT_ENABLE_GRAPHICAL:-0} == 1 || -n "${DISPLAY:-}" || -n "${WAYLAND_DISPLAY:-}" ]]; then
    if [[ -n "$modern_java" && -x "$modern_java" ]]; then
      desktop_graphical_java="$modern_java"
    else
      desktop_graphical_java="$base_java"
    fi
    start_desktop_target "$desktop_graphical_java" "graphical" "$desktop_graphical_ready" \
      "$work_dir/java-screenshot-logs/graphical.log" "graphical" \
      "$desktop_connector_class" "$desktop_plugin_class" "$desktop_psk_hex"
    start_desktop_target "$desktop_graphical_java" "graphical-header" "$desktop_graphical_header_ready" \
      "$work_dir/java-screenshot-logs/graphical-header.log" "graphical" \
      "$desktop_connector_class" "$desktop_plugin_class" "$desktop_psk_hex" \
      "header" "base64url" "X-Desktop-Frame" "text/plain; charset=utf-8"
    start_desktop_target "$desktop_graphical_java" "graphical-cookie" "$desktop_graphical_cookie_ready" \
      "$work_dir/java-screenshot-logs/graphical-cookie.log" "graphical" \
      "$desktop_connector_class" "$desktop_plugin_class" "$desktop_psk_hex" \
      "cookie" "base64url" "nnep_desktop_frame" "application/json"
  fi
  desktop_pids=("${pids[@]}")

  export DESKTOP_SCREENSHOT_JAVA_PSK_HEX="$desktop_psk_hex"
  export DESKTOP_SCREENSHOT_JAVA_HEADLESS_READY="$desktop_headless_ready"
  if [[ -f "$desktop_cropped_ready" ]]; then
    export DESKTOP_SCREENSHOT_JAVA_CROPPED_READY="$desktop_cropped_ready"
  else
    unset DESKTOP_SCREENSHOT_JAVA_CROPPED_READY 2>/dev/null || true
  fi
  if [[ -f "$desktop_graphical_ready" ]]; then
    export DESKTOP_SCREENSHOT_JAVA_GRAPHICAL_READY="$desktop_graphical_ready"
  else
    unset DESKTOP_SCREENSHOT_JAVA_GRAPHICAL_READY 2>/dev/null || true
  fi
  if [[ -f "$desktop_graphical_header_ready" ]]; then
    export DESKTOP_SCREENSHOT_JAVA_HEADER_READY="$desktop_graphical_header_ready"
  else
    unset DESKTOP_SCREENSHOT_JAVA_HEADER_READY 2>/dev/null || true
  fi
  if [[ -f "$desktop_graphical_cookie_ready" ]]; then
    export DESKTOP_SCREENSHOT_JAVA_COOKIE_READY="$desktop_graphical_cookie_ready"
  else
    unset DESKTOP_SCREENSHOT_JAVA_COOKIE_READY 2>/dev/null || true
  fi
  go_interop_test -run '^TestDesktopScreenshotJavaInterop$'
  if [[ ${#desktop_pids[@]} -gt 0 ]]; then
    for pid in "${desktop_pids[@]}"; do
      if [[ "$pid" != "$fixture_pid" ]]; then
        kill "$pid" >/dev/null 2>&1 || true
        wait "$pid" >/dev/null 2>&1 || true
      fi
    done
  fi
else
  echo 'Java desktop screenshot target not compiled; skipped target interop.' >&2
fi

if command -v dotnet >/dev/null; then
  dotnet_harness() {
    local project="$1"
    shift
    local assembly
    assembly="$(basename "${project%.csproj}")"
    dotnet build "$project" -c Release -nologo -v quiet -p:BaseOutputPath="$work_dir/dotnet-harness/bin/$assembly/" -p:BaseIntermediateOutputPath="$work_dir/dotnet-harness/obj/$assembly/"
    dotnet "$work_dir/dotnet-harness/bin/$assembly/Release/net8.0/$assembly.dll" "$@"
  }
  dotnet build tests/interop/dotnet/test/plugins/TestPlugin.csproj -c Release -p:PluginName=KvEchoV1 -p:PluginSource=KvEchoV1.cs -o "$work_dir/dotnet-p1" -nologo -v quiet
  dotnet build tests/interop/dotnet/test/plugins/TestPlugin.csproj -c Release -p:PluginName=KvEchoV2 -p:PluginSource=KvEchoV2.cs -o "$work_dir/dotnet-p2" -nologo -v quiet
  dotnet build tests/interop/dotnet/test/plugins/TestPlugin.csproj -c Release -p:PluginName=FaultThrow -p:PluginSource=FaultThrow.cs -o "$work_dir/dotnet-p3" -nologo -v quiet
  dotnet build tests/interop/dotnet/test/plugins/TestPlugin.csproj -c Release -p:PluginName=FaultBadAbi -p:PluginSource=FaultBadAbi.cs -o "$work_dir/dotnet-p4" -nologo -v quiet
  mv "$work_dir/dotnet-p1/KvEchoV1.dll" "$work_dir/test-plugins/KvEchoV1.dll"
  mv "$work_dir/dotnet-p2/KvEchoV2.dll" "$work_dir/test-plugins/KvEchoV2.dll"
  mv "$work_dir/dotnet-p3/FaultThrow.dll" "$work_dir/test-plugins/FaultThrow.dll"
  mv "$work_dir/dotnet-p4/FaultBadAbi.dll" "$work_dir/test-plugins/FaultBadAbi.dll"
  go_interop_test -run '^TestGeneratePluginFixtures$'

  dotnet_harness tests/interop/dotnet/test/SingleDllHarness.csproj \
    internal/assets/dist/NoOneConnector.dll "$work_dir/testdata/vectors.json" "$work_dir/testdata/out_dotnet.json"
  go_interop_test -run '^TestVerifyDotNetInterop$'
  dotnet_harness tests/interop/dotnet/test-plugin/PluginHarness.csproj \
    internal/assets/dist/NoOneConnector.dll "$work_dir/testdata/plugin_fixture_dotnet.json" "$work_dir/testdata/plugin_out_dotnet.json"
  go_interop_test -run '^TestVerifyPluginDotNetInterop$'
  dotnet_harness tests/interop/dotnet/test/PluginLifecycleHarness.csproj \
    internal/assets/dist/NoOneConnector.dll "$work_dir/test-plugins/KvEchoV1.dll" "$work_dir/test-plugins/KvEchoV2.dll" \
    internal/assets/dist/NoOneConnector_net8.dll
  dotnet_harness tests/interop/dotnet/test/BuiltinApiHarness.csproj internal/assets/dist/NoOneConnector.dll
  dotnet_harness tests/interop/dotnet/test/AshxHarness.csproj \
    internal/assets/dist/NoOneConnector.dll internal/assets/dist/mux/NoOneMuxEngine.dll
  dotnet build tests/interop/dotnet/test/MiddlewareHarness.csproj -c Release -nologo -v quiet \
    -p:BaseOutputPath="$work_dir/dotnet-harness/bin/MiddlewareHarness/" \
    -p:BaseIntermediateOutputPath="$work_dir/dotnet-harness/obj/MiddlewareHarness/"
  dotnet_os_suffix="unix"
  if [[ "$(uname -s)" == "Linux" ]]; then
    dotnet_os_suffix="linux"
  fi
  dotnet_harness tests/interop/dotnet/test/BuiltinPluginsHarness.csproj \
    internal/assets/dist/plugins/FsManagerPlugin.dll internal/assets/dist/plugins/CmdExecPlugin.dll internal/assets/dist/plugins/PortScanPlugin.dll \
    internal/assets/dist/plugins/DiagSysInfoPlugin.dll internal/assets/dist/plugins/ProcNetPlugin.dll internal/assets/dist/plugins/HttpRepeaterPlugin.dll \
    internal/assets/dist/plugins/FsManagerPlugin_net8_unix.dll internal/assets/dist/plugins/CmdExecPlugin_net8_unix.dll internal/assets/dist/plugins/PortScanPlugin_net8.dll \
    "internal/assets/dist/plugins/ProcNetPlugin_net8_${dotnet_os_suffix}.dll" internal/assets/dist/plugins/HttpRepeaterPlugin_net8.dll \
    internal/assets/dist/plugins/DbManagerPlugin.dll internal/assets/dist/plugins/DbManagerPlugin_net8.dll \
    internal/assets/dist/plugins/DbInspectorPlugin.dll internal/assets/dist/plugins/DbInspectorPlugin_net8.dll \
    internal/assets/dist/plugins/ArchivePackPlugin.dll internal/assets/dist/plugins/ArchivePackPlugin_net8.dll \
    internal/assets/dist/plugins/ReconPlugin.dll internal/assets/dist/plugins/ReconPlugin_net8.dll \
    internal/assets/dist/plugins/DesktopScreenshotPlugin.dll internal/assets/dist/plugins/DesktopScreenshotPlugin_net8_win.dll \
    internal/assets/dist/plugins/DotNetConfigAuditPlugin.dll internal/assets/dist/plugins/DotNetConfigAuditPlugin_net8.dll
  dotnet_harness tests/interop/dotnet/test/DotNetCodeExecHarness.csproj \
    internal/assets/dist/NoOneConnector.dll internal/assets/dist/NoOneConnector_net8.dll \
    internal/assets/dist/plugins/DotNetAssemblyPlugin.dll internal/assets/dist/plugins/DotNetAssemblyPlugin_net8.dll \
    internal/assets/dist/plugins/DotNetSnippetPlugin.dll internal/assets/dist/plugins/DotNetSnippetPlugin_net8.dll \
    internal/assets/dist/plugins/DotNetInteropPlugin.dll internal/assets/dist/plugins/DotNetInteropPlugin_net8.dll \
    internal/assets/dist/plugins/DotNetBundlePlugin.dll internal/assets/dist/plugins/DotNetBundlePlugin_net8.dll
  native_helper_bin=""
  case "$(uname -s)/$(uname -m)" in
    Darwin/arm64) native_helper_bin="internal/assets/dist/native_helper/noone-native-helper-darwin-arm64" ;;
    Darwin/x86_64) native_helper_bin="internal/assets/dist/native_helper/noone-native-helper-darwin-x86_64" ;;
    Linux/x86_64) native_helper_bin="internal/assets/dist/native_helper/noone-native-helper-linux-x86_64" ;;
    Linux/aarch64|Linux/arm64) native_helper_bin="internal/assets/dist/native_helper/noone-native-helper-linux-aarch64" ;;
  esac
  if [[ -n "$native_helper_bin" && -f "$native_helper_bin" ]]; then
    dotnet_harness tests/interop/dotnet/test/DotNetNativeHelperHarness.csproj \
      internal/assets/dist/NoOneConnector.dll internal/assets/dist/NoOneConnector_net8.dll \
      internal/assets/dist/codeexec/DotNetNativeHelperPlugin.dll internal/assets/dist/codeexec/DotNetNativeHelperPlugin_net8.dll \
      "$native_helper_bin"
  else
    echo "No matching native helper binary for $(uname -s)/$(uname -m); skipped DotNetNativeHelperHarness." >&2
  fi
  dotnet_harness tests/interop/dotnet/test/StageHarness.csproj \
    internal/assets/dist/NoOneConnector.dll internal/assets/dist/mux/NoOneMuxEngine.dll
  dotnet_harness tests/interop/dotnet/test/MuxHarness.csproj \
    internal/assets/dist/NoOneConnector.dll internal/assets/dist/plugins/CmdExecPlugin.dll internal/assets/dist/mux/NoOneMuxEngine.dll
  dotnet_harness tests/interop/dotnet/test/TransportHarness.csproj \
    internal/assets/dist/NoOneConnector.dll internal/assets/dist/mux/NoOneMuxEngine.dll internal/assets/dist/mux/DotNetCoreStreamBridge.dll

  if command -v mcs >/dev/null && command -v mono >/dev/null; then
    mcs -langversion:3 -out:"$work_dir/MonoHarness.exe" tests/interop/dotnet/test/MonoHarness.cs
    mono "$work_dir/MonoHarness.exe" internal/assets/dist/NoOneConnector.dll "$work_dir/testdata/vectors.json" "$work_dir/testdata/out_mono.json"
    go_interop_test -run '^TestVerifyMonoInterop$'
    mcs -define:MONO_HARNESS -out:"$work_dir/MonoCodeExecHarness.exe" tests/interop/dotnet/test/DotNetCodeExecHarness.cs
    mono "$work_dir/MonoCodeExecHarness.exe" \
      internal/assets/dist/NoOneConnector.dll \
      internal/assets/dist/plugins/DotNetAssemblyPlugin.dll \
      internal/assets/dist/plugins/DotNetSnippetPlugin.dll \
      internal/assets/dist/plugins/DotNetInteropPlugin.dll \
      internal/assets/dist/plugins/DotNetBundlePlugin.dll
  else
    echo 'Mono compiler/runtime unavailable; skipped Mono harness.' >&2
  fi
else
  echo '.NET SDK unavailable; skipped .NET harness execution.' >&2
fi

if command -v node >/dev/null; then
  node tests/interop/node/verify_fixture.js "$work_dir/testdata/vectors.json" "$work_dir/testdata/out_node.json"
  go_interop_test -run '^TestVerifyNodeInterop$'
  node tests/interop/node/verify_plugin_fixture.js
  node tests/interop/node/verify_stage_fixture.js
  node tests/interop/node/verify_stream_fixture.js
  node tests/interop/node/verify_transport_fixture.js
  node tests/interop/asp/verify_fixture.js "$work_dir/testdata/vectors.json" "$work_dir/testdata/out_asp.json"
  go_interop_test -run '^TestVerifyASPInterop$'
  node tests/interop/asp/verify_plugin_fixture.js "$work_dir/testdata/plugin_fixture_asp.json" "$work_dir/testdata/plugin_out_asp.json" "$work_dir/asp-payloads"
  node tests/interop/asp/verify_review_regressions.js "$work_dir/testdata/vectors.json"
else
  echo 'Node.js unavailable; skipped Node and Classic ASP harness execution.' >&2
fi

if command -v node >/dev/null && command -v dotnet >/dev/null; then
  bridge_root="$work_dir/asp-bridge"
  mkdir -p "$bridge_root/port" "$bridge_root/recon" "$bridge_root/cli"
  dotnet build tests/interop/asp/BridgePlugin.csproj -c Release -nologo -v quiet \
    -p:BridgePayloadSource="$work_dir/asp-payloads/PortScanPlugin.cs" \
    -p:BridgeAssemblyName=AspPortScanBridge \
    -p:BaseIntermediateOutputPath="$bridge_root/obj-port/" \
    -p:BaseOutputPath="$bridge_root/bin-port/" \
    -o "$bridge_root/port"
  dotnet build tests/interop/asp/BridgePlugin.csproj -c Release -nologo -v quiet \
    -p:BridgePayloadSource="$work_dir/asp-payloads/ReconPlugin.cs" \
    -p:BridgeAssemblyName=AspReconBridge \
    -p:BaseIntermediateOutputPath="$bridge_root/obj-recon/" \
    -p:BaseOutputPath="$bridge_root/bin-recon/" \
    -o "$bridge_root/recon"
  dotnet build tests/interop/asp/BridgeCli.csproj -c Release -nologo -v quiet \
    -p:BaseIntermediateOutputPath="$bridge_root/obj-cli/" \
    -p:BaseOutputPath="$bridge_root/bin-cli/" \
    -o "$bridge_root/cli"
  node tests/interop/asp/verify_bridge_fixture.js \
    "$bridge_root/port/AspPortScanBridge.dll" \
    "$bridge_root/recon/AspReconBridge.dll" \
    "$bridge_root/cli/BridgeCli.dll" \
    "$work_dir/net_fixture.json"
else
  echo 'Classic ASP bridge fixture verification skipped (requires Node.js and .NET SDK).' >&2
fi

if [[ ${VERIFY_NODE16_DOCKER:-0} == 1 ]] && command -v docker >/dev/null; then
  docker run --rm -e APP_ENV="$APP_ENV" -e TEST_DB_SECRET="$TEST_DB_SECRET" -v "$repo_root:/work" -w /work node:16-alpine \
    node tests/interop/node/verify_fixture.js .interop-work/testdata/vectors.json .interop-work/testdata/out_node.json
  go_interop_test -run '^TestVerifyNodeInterop$'
  docker run --rm -e APP_ENV="$APP_ENV" -e TEST_DB_SECRET="$TEST_DB_SECRET" -v "$repo_root:/work" -w /work node:16-alpine \
    node tests/interop/node/verify_plugin_fixture.js
  docker run --rm -e APP_ENV="$APP_ENV" -e TEST_DB_SECRET="$TEST_DB_SECRET" -v "$repo_root:/work" -w /work node:16-alpine \
    node tests/interop/node/verify_stage_fixture.js
  docker run --rm -e APP_ENV="$APP_ENV" -e TEST_DB_SECRET="$TEST_DB_SECRET" -v "$repo_root:/work" -w /work node:16-alpine \
    node tests/interop/node/verify_stream_fixture.js
  docker run --rm -e APP_ENV="$APP_ENV" -e TEST_DB_SECRET="$TEST_DB_SECRET" -v "$repo_root:/work" -w /work node:16-alpine \
    node tests/interop/node/verify_transport_fixture.js
fi

if command -v php >/dev/null; then
  php tests/interop/php/verify_fixture.php "$work_dir/testdata/vectors.json" "$work_dir/testdata/out_php.json"
  go_interop_test -run '^TestVerifyPHPInterop$'
  php tests/interop/php/verify_plugin_fixture.php "$work_dir/testdata/plugin_fixture_php.json" "$work_dir/testdata/plugin_out_php.json"
  php tests/interop/php/verify_review_regressions.php "$work_dir/testdata/vectors.json"
elif command -v docker >/dev/null; then
  docker run --rm -e APP_ENV="$APP_ENV" -e TEST_DB_SECRET="$TEST_DB_SECRET" -v "$repo_root:/work" -w /work php:8.3-cli \
    php tests/interop/php/verify_fixture.php .interop-work/testdata/vectors.json .interop-work/testdata/out_php.json
  go_interop_test -run '^TestVerifyPHPInterop$'
  docker run --rm -e APP_ENV="$APP_ENV" -e TEST_DB_SECRET="$TEST_DB_SECRET" -v "$repo_root:/work" -w /work php:8.3-cli \
    php tests/interop/php/verify_plugin_fixture.php .interop-work/testdata/plugin_fixture_php.json .interop-work/testdata/plugin_out_php.json
  docker run --rm -e APP_ENV="$APP_ENV" -e TEST_DB_SECRET="$TEST_DB_SECRET" -v "$repo_root:/work" -w /work php:8.3-cli \
    php tests/interop/php/verify_review_regressions.php .interop-work/testdata/vectors.json
else
  echo 'PHP and Docker unavailable; skipped PHP fixture and built-in plugin verification.' >&2
fi
