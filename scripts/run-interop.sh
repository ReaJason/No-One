#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$repo_root"

skip_build=0
if [[ ${1:-} == --skip-build ]]; then
  skip_build=1
elif [[ $# -gt 0 ]]; then
  echo "Usage: $0 [--skip-build]" >&2
  exit 2
fi

if [[ $skip_build -eq 0 ]]; then
  ./scripts/build-assets.sh
fi

jdk_bin="${JDK8_HOME:+$JDK8_HOME/bin/}"
if [[ -z "$jdk_bin" && -x /usr/libexec/java_home ]]; then
  jdk8=$(/usr/libexec/java_home -v 1.8 2>/dev/null || true)
  if [[ -n "$jdk8" ]]; then
    jdk_bin="$jdk8/bin/"
  fi
fi
javac="${jdk_bin}javac"

# Place temporary interop artifacts under repo_root so Docker bind-mounts work reliably on macOS.
work_dir="$repo_root/.interop-work"
rm -rf "$work_dir"
mkdir -p "$work_dir/test-plugins" "$work_dir/testdata" "$work_dir/java-harness" \
  "$work_dir/java-v1" "$work_dir/java-v2" "$work_dir/java-fault"
trap 'rm -rf "$work_dir"' EXIT

# Build test-only dummy plugins (never written into internal/assets/dist)
"$javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-v1" tests/interop/java/plugins/v1/KvEchoPlugin.java
"$javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-v2" tests/interop/java/plugins/v2/KvEchoPlugin.java
"$javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-fault" \
  tests/interop/java/plugins/FaultThrowPlugin.java \
  tests/interop/java/plugins/FaultBadAbiPlugin.java

mv "$work_dir/java-v1/KvEchoPlugin.class" "$work_dir/test-plugins/KvEchoV1.class"
mv "$work_dir/java-v2/KvEchoPlugin.class" "$work_dir/test-plugins/KvEchoV2.class"
mv "$work_dir/java-fault/FaultThrowPlugin.class" "$work_dir/test-plugins/FaultThrowPlugin.class"
mv "$work_dir/java-fault/FaultBadAbiPlugin.class" "$work_dir/test-plugins/FaultBadAbiPlugin.class"

dotnet build tests/interop/dotnet/test/plugins/TestPlugin.csproj -c Release -p:PluginName=KvEchoV1 -p:PluginSource=KvEchoV1.cs -o "$work_dir/dotnet-p1" -nologo -v quiet
dotnet build tests/interop/dotnet/test/plugins/TestPlugin.csproj -c Release -p:PluginName=KvEchoV2 -p:PluginSource=KvEchoV2.cs -o "$work_dir/dotnet-p2" -nologo -v quiet
dotnet build tests/interop/dotnet/test/plugins/TestPlugin.csproj -c Release -p:PluginName=FaultThrow -p:PluginSource=FaultThrow.cs -o "$work_dir/dotnet-p3" -nologo -v quiet
dotnet build tests/interop/dotnet/test/plugins/TestPlugin.csproj -c Release -p:PluginName=FaultBadAbi -p:PluginSource=FaultBadAbi.cs -o "$work_dir/dotnet-p4" -nologo -v quiet

mv "$work_dir/dotnet-p1/KvEchoV1.dll" "$work_dir/test-plugins/KvEchoV1.dll"
mv "$work_dir/dotnet-p2/KvEchoV2.dll" "$work_dir/test-plugins/KvEchoV2.dll"
mv "$work_dir/dotnet-p3/FaultThrow.dll" "$work_dir/test-plugins/FaultThrow.dll"
mv "$work_dir/dotnet-p4/FaultBadAbi.dll" "$work_dir/test-plugins/FaultBadAbi.dll"

# Inject deterministic test env vars to verify full env collection across ALL runtimes
export APP_ENV="lab-isolated"
export TEST_DB_SECRET="super-secret-password-999"
export NOONE_INTEROP_WORK_DIR="$work_dir"
export NOONE_STRICT_INTEROP="1"

go_interop_test() {
  "${GO_BIN:-go}" test -tags interop -v -count=1 "$@" ./tests/interop/...
}

# Run Go NNEP unit tests + generate interop fixtures + live Node PluginClient test
"${GO_BIN:-go}" test -v -count=1 ./internal/nnep/...
go_interop_test -skip '^TestVerify'

# ==================== Java 8 + Modern Java ====================
"$javac" -d "$work_dir/java-harness" tests/interop/java/SingleClassHarness.java tests/interop/java/PluginHarness.java
"${jdk_bin}java" -cp "$work_dir/java-harness" SingleClassHarness internal/assets/dist/NoOneConnector.class "$work_dir/testdata/fixture.json" "$work_dir/testdata/out_java8.json"
go_interop_test -run '^TestVerifyJava8Interop$'
"${jdk_bin}java" -cp "$work_dir/java-harness" PluginHarness internal/assets/dist/NoOneConnector.class "$work_dir/testdata/plugin_fixture_java.json" "$work_dir/testdata/plugin_out_java8.json"
go_interop_test -run '^TestVerifyPluginJava8Interop$'

modern_java=${MODERN_JAVA:-$(command -v java || true)}
if [[ -n "$modern_java" && -x "$modern_java" ]]; then
  "$modern_java" -cp "$work_dir/java-harness" SingleClassHarness internal/assets/dist/NoOneConnector.class "$work_dir/testdata/fixture.json" "$work_dir/testdata/out_java27.json"
  go_interop_test -run '^TestVerifyJava27Interop$'
  "$modern_java" -cp "$work_dir/java-harness" PluginHarness internal/assets/dist/NoOneConnector.class "$work_dir/testdata/plugin_fixture_java.json" "$work_dir/testdata/plugin_out_java_modern.json"
  go_interop_test -run '^TestVerifyPluginJavaModernInterop$'
fi

# ==================== .NET 8 (loads net35 DLLs + collectible ALC) ====================
dotnet run --project tests/interop/dotnet/test/SingleDllHarness.csproj -c Release -- internal/assets/dist/NoOneConnector.dll "$work_dir/testdata/fixture.json" "$work_dir/testdata/out_dotnet.json"
go_interop_test -run '^TestVerifyDotNetInterop$'
dotnet run --project tests/interop/dotnet/test-plugin/PluginHarness.csproj -c Release -- internal/assets/dist/NoOneConnector.dll "$work_dir/testdata/plugin_fixture_dotnet.json" "$work_dir/testdata/plugin_out_dotnet.json"
go_interop_test -run '^TestVerifyPluginDotNetInterop$'

if command -v mcs >/dev/null && command -v mono >/dev/null; then
  mcs -langversion:3 -out:"$work_dir/MonoHarness.exe" tests/interop/dotnet/test/MonoHarness.cs
  mono "$work_dir/MonoHarness.exe" internal/assets/dist/NoOneConnector.dll "$work_dir/testdata/fixture.json" "$work_dir/testdata/out_mono.json"
  go_interop_test -run '^TestVerifyMonoInterop$'
fi

# ==================== Node.js (Local + Docker node:16-alpine) & Classic ASP (ES3) ====================
if command -v node >/dev/null; then
  node tests/interop/node/verify_fixture.js "$work_dir/testdata/fixture.json" "$work_dir/testdata/out_node.json"
  go_interop_test -run '^TestVerifyNodeInterop$'
  node tests/interop/node/verify_plugin_fixture.js "$work_dir/testdata/plugin_fixture_node.json" "$work_dir/testdata/plugin_out_node.json"
  go_interop_test -run '^TestVerifyPluginNodeInterop$'

  node tests/interop/asp/verify_fixture.js "$work_dir/testdata/fixture.json" "$work_dir/testdata/out_asp.json"
  go_interop_test -run '^TestVerifyASPInterop$'
  node tests/interop/asp/verify_plugin_fixture.js "$work_dir/testdata/plugin_fixture_asp.json" "$work_dir/testdata/plugin_out_asp.json"
  go_interop_test -run '^TestVerifyPluginASPInterop$'
fi

if [[ ${VERIFY_NODE16_DOCKER:-1} == 1 ]] && command -v docker >/dev/null; then
  docker run --rm -e APP_ENV="$APP_ENV" -e TEST_DB_SECRET="$TEST_DB_SECRET" -v "$repo_root:/work" -w /work node:16-alpine \
    node tests/interop/node/verify_fixture.js .interop-work/testdata/fixture.json .interop-work/testdata/out_node.json
  go_interop_test -run '^TestVerifyNodeInterop$'
  docker run --rm -e APP_ENV="$APP_ENV" -e TEST_DB_SECRET="$TEST_DB_SECRET" -v "$repo_root:/work" -w /work node:16-alpine \
    node tests/interop/node/verify_plugin_fixture.js .interop-work/testdata/plugin_fixture_node.json .interop-work/testdata/plugin_out_node.json
  go_interop_test -run '^TestVerifyPluginNodeInterop$'
fi

# ==================== PHP 5.6 / 7.4 / 8.3 ====================
if command -v php >/dev/null; then
  php tests/interop/php/verify_fixture.php "$work_dir/testdata/fixture.json" "$work_dir/testdata/out_php.json"
  go_interop_test -run '^TestVerifyPHPInterop$'
  php tests/interop/php/verify_plugin_fixture.php "$work_dir/testdata/plugin_fixture_php.json" "$work_dir/testdata/plugin_out_php.json"
  go_interop_test -run '^TestVerifyPluginPHPInterop$'
elif command -v docker >/dev/null; then
  for tag in ${PHP_DOCKER_TAGS:-5.6-cli 7.4-cli 8.3-cli}; do
    docker run --rm -e APP_ENV="$APP_ENV" -e TEST_DB_SECRET="$TEST_DB_SECRET" -v "$repo_root:/work" -w /work "php:$tag" \
      php tests/interop/php/verify_fixture.php .interop-work/testdata/fixture.json .interop-work/testdata/out_php.json
    go_interop_test -run '^TestVerifyPHPInterop$'
    docker run --rm -e APP_ENV="$APP_ENV" -e TEST_DB_SECRET="$TEST_DB_SECRET" -v "$repo_root:/work" -w /work "php:$tag" \
      php tests/interop/php/verify_plugin_fixture.php .interop-work/testdata/plugin_fixture_php.json .interop-work/testdata/plugin_out_php.json
    go_interop_test -run '^TestVerifyPluginPHPInterop$'
  done
else
  echo 'Skipped PHP fixture verification (php and docker unavailable).' >&2
fi
