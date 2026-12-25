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

jdk_bin="${JDK8_HOME:+$JDK8_HOME/bin/}"
if [[ -z "$jdk_bin" && -x /usr/libexec/java_home ]]; then
  jdk8=$(/usr/libexec/java_home -v 1.8 2>/dev/null || true)
  if [[ -n "$jdk8" ]]; then
    jdk_bin="$jdk8/bin/"
  fi
fi

work_dir="$repo_root/.interop-work"
rm -rf "$work_dir"
mkdir -p "$work_dir/test-plugins" "$work_dir/testdata" "$work_dir/java-harness" \
  "$work_dir/java-v1" "$work_dir/java-v2" "$work_dir/java-fault"
fixture_pid=""
cleanup_interop() {
  if [[ -n "$fixture_pid" ]]; then
    kill "$fixture_pid" >/dev/null 2>&1 || true
    wait "$fixture_pid" >/dev/null 2>&1 || true
  fi
  rm -rf "$work_dir"
}
trap cleanup_interop EXIT

export APP_ENV="lab-isolated"
export TEST_DB_SECRET="super-secret-password-999"
export NOONE_INTEROP_WORK_DIR="$work_dir"
export NOONE_STRICT_INTEROP="1"
export NOONE_NET_FIXTURE_CONFIG="$work_dir/net_fixture.json"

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

if [[ -n "$jdk_bin" && -x "${jdk_bin}javac" && -x "${jdk_bin}java" ]]; then
  javac="${jdk_bin}javac"
  "$javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-v1" tests/interop/java/plugins/v1/KvEchoPlugin.java
  "$javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-v2" tests/interop/java/plugins/v2/KvEchoPlugin.java
  "$javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-fault" \
    tests/interop/java/plugins/FaultThrowPlugin.java \
    tests/interop/java/plugins/FaultBadAbiPlugin.java
  mv "$work_dir/java-v1/KvEchoPlugin.class" "$work_dir/test-plugins/KvEchoV1.class"
  mv "$work_dir/java-v2/KvEchoPlugin.class" "$work_dir/test-plugins/KvEchoV2.class"
  mv "$work_dir/java-fault/FaultThrowPlugin.class" "$work_dir/test-plugins/FaultThrowPlugin.class"
  mv "$work_dir/java-fault/FaultBadAbiPlugin.class" "$work_dir/test-plugins/FaultBadAbiPlugin.class"

  "$javac" -cp internal/assets/dist -d "$work_dir/java-harness" \
    tests/interop/java/SingleClassHarness.java \
    tests/interop/java/VectorsHarness.java \
    tests/interop/java/PluginHarness.java \
    tests/interop/java/JavaContainerSplitHarness.java
  mkdir -p "$work_dir/java-integration"
  "$javac" -cp internal/assets/dist -d "$work_dir/java-integration" tests/interop/java/NNEP2IntegrationHarness.java
  "${jdk_bin}java" -cp "$work_dir/java-harness" VectorsHarness \
    internal/assets/dist/NoOneConnector.class "$work_dir/testdata/vectors.json"
  "${jdk_bin}java" -cp "$work_dir/java-harness" SingleClassHarness \
    internal/assets/dist/NoOneConnector.class "$work_dir/testdata/vectors.json" "$work_dir/testdata/out_java8.json"
  go_interop_test -run '^TestVerifyJava8Interop$'
  "${jdk_bin}java" -cp "$work_dir/java-harness:internal/assets/dist:internal/assets/dist/plugins" PluginHarness \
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
    internal/assets/dist/plugins/ReconPlugin.class
  "${jdk_bin}java" -cp "$work_dir/java-harness" JavaContainerSplitHarness \
    internal/assets/dist/plugins "$work_dir/jc-split-j8"
  java_os_suffix="unix"
  if [[ "$(uname -s)" == "Linux" ]]; then
    java_os_suffix="linux"
  fi
  "${jdk_bin}java" -cp "$work_dir/java-harness:internal/assets/dist" PluginHarness \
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
    internal/assets/dist/plugins/ReconPlugin.class
  "${jdk_bin}java" -cp "$work_dir/java-integration:internal/assets/dist" NNEP2IntegrationHarness \
    "$work_dir/testdata/vectors.json" "$work_dir/java-stream.bin" "$work_dir/testdata/java_stream_frames.hex"

  modern_java=${MODERN_JAVA:-$(command -v java || true)}
  if [[ -n "$modern_java" && -x "$modern_java" && "$modern_java" != "${jdk_bin}java" ]]; then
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
      internal/assets/dist/plugins/ReconPlugin.class
    "$modern_java" -cp "$work_dir/java-harness" JavaContainerSplitHarness \
      internal/assets/dist/plugins "$work_dir/jc-split-modern"
  fi
else
  echo 'JDK 8 unavailable; skipped Java harness execution.' >&2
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
    internal/assets/dist/NoOneConnector.dll "$work_dir/test-plugins/KvEchoV1.dll" "$work_dir/test-plugins/KvEchoV2.dll"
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
    internal/assets/dist/plugins/ReconPlugin.dll internal/assets/dist/plugins/ReconPlugin_net8.dll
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
