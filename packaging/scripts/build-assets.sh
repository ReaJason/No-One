#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$repo_root"

jdk8_bin="${JDK8_HOME:+$JDK8_HOME/bin/}"
if [[ -z "$jdk8_bin" && -x /usr/libexec/java_home ]]; then
  jdk8=$(/usr/libexec/java_home -v 1.8 2>/dev/null || true)
  if [[ -n "$jdk8" ]]; then
    jdk8_bin="$jdk8/bin/"
  fi
fi
javac8="${jdk8_bin}javac"

modern_javac=""
if [[ -n "${MODERN_JAVA:-}" ]]; then
  cand="$(dirname "$MODERN_JAVA")/javac"
  if [[ -x "$cand" ]]; then
    modern_javac="$cand"
  fi
fi
if [[ -z "$modern_javac" ]] && command -v javac >/dev/null 2>&1; then
  if javac --help 2>&1 | grep -q -- '--release'; then
    modern_javac="$(command -v javac)"
  fi
fi
if [[ -z "$modern_javac" && -x /usr/libexec/java_home ]]; then
  jdk_mod=$(/usr/libexec/java_home -v 17 2>/dev/null || /usr/libexec/java_home -v 11+ 2>/dev/null || true)
  if [[ -n "$jdk_mod" && -x "$jdk_mod/bin/javac" ]]; then
    modern_javac="$jdk_mod/bin/javac"
  fi
fi
if [[ -z "$modern_javac" ]]; then
  echo 'A modern JDK 11+ javac (supporting --release 8 and --release 11) is required to build multi-version Java plugins.' >&2
  exit 1
fi

work_dir=$(mktemp -d /tmp/noone-build-assets.XXXXXX)
trap 'rm -rf "$work_dir"' EXIT

if ! command -v "$javac8" >/dev/null 2>&1 && [[ ! -x "$javac8" ]]; then
  echo "JDK 8 javac ($javac8) not found. Set JDK8_HOME to a JDK 8 installation supporting -source 1.5 -target 1.5." >&2
  exit 1
fi
probe_dir="$work_dir/javac8-probe"
mkdir -p "$probe_dir"
printf 'final class _NoOneProbe15 {}\n' > "$probe_dir/_NoOneProbe15.java"
if ! "$javac8" -g:none -source 1.5 -target 1.5 -d "$probe_dir" "$probe_dir/_NoOneProbe15.java" >/dev/null 2>&1; then
  echo "javac ($javac8) does not support -source 1.5 -target 1.5. Set JDK8_HOME to a JDK 8 installation." >&2
  exit 1
fi

dist_dir="internal/assets/dist"
rm -rf "$dist_dir/plugins"
rm -rf "$dist_dir/priv"
rm -rf "$dist_dir/codeexec"
mkdir -p "$dist_dir/plugins" "$dist_dir/priv" "$dist_dir/mux" "$dist_dir/codeexec" "$dist_dir/codeexec/jna"

compile_java_single() {
  local compiler="$1"
  local level="$2"
  local src="$3"
  local out_file="$4"
  local cls_name
  cls_name="$(basename "${src%.java}")"
  local stage_dir="$work_dir/java-$cls_name"
  mkdir -p "$stage_dir"

  if [[ "$level" == "1.5" ]]; then
    "$compiler" -g:none -source 1.5 -target 1.5 -d "$stage_dir" "$src"
  else
    "$compiler" -g:none --release "$level" -d "$stage_dir" "$src"
  fi

  local classes=("$stage_dir"/*.class)
  if [[ ${#classes[@]} -ne 1 || ! -f "$stage_dir/$cls_name.class" ]]; then
    echo "$src must compile to a single $cls_name.class without inner/synthetic classes (got: ${classes[*]})." >&2
    exit 1
  fi
  mv "$stage_dir/$cls_name.class" "$out_file"
}

# 1. Build Java 1.5 core connector, mux engine, and baseline universal plugins (major 49.0)
compile_java_single "$javac8" "1.5" "runtimes/connectors/java/NoOneConnector.java" "$dist_dir/NoOneConnector.class"
compile_java_single "$javac8" "1.5" "runtimes/connectors/java/mux/NoOneMuxEngine.java" "$dist_dir/mux/NoOneMuxEngine.class"

# 1a. Build JDK 8+ modern core connector and mux engine (major 52.0)
compile_java_single "$modern_javac" "8" "runtimes/connectors/java/NoOneConnector_j8.java" "$dist_dir/NoOneConnector_j8.class"
compile_java_single "$modern_javac" "8" "runtimes/connectors/java/mux/NoOneMuxEngine_j8.java" "$dist_dir/mux/NoOneMuxEngine_j8.class"

compile_java_single "$javac8" "1.5" "runtimes/plugins/diag_sys_info/java/DiagSysInfoPlugin.java" "$dist_dir/plugins/DiagSysInfoPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/fs_manager/java/FsManagerPlugin.java" "$dist_dir/plugins/FsManagerPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/cmd_exec/java/CmdExecPlugin.java" "$dist_dir/plugins/CmdExecPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/port_scan/java/PortScanPlugin.java" "$dist_dir/plugins/PortScanPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/recon/java/ReconPlugin.java" "$dist_dir/plugins/ReconPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/proc_net/java/ProcNetPlugin.java" "$dist_dir/plugins/ProcNetPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/http_repeater/java/HttpRepeaterPlugin.java" "$dist_dir/plugins/HttpRepeaterPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/db_manager/java/DbManagerPlugin.java" "$dist_dir/plugins/DbManagerPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/db_inspector/java/DbInspectorPlugin.java" "$dist_dir/plugins/DbInspectorPlugin.class"
for jc_cls in \
  JavaContainerProbePlugin \
  TomcatContainerPlugin \
  GlassFishContainerPlugin \
  InforSuiteContainerPlugin \
  TongWebContainerPlugin \
  BesContainerPlugin \
  JettyContainerPlugin \
  Jetty5ContainerPlugin \
  UndertowContainerPlugin \
  WebLogicContainerPlugin \
  WebSphereContainerPlugin \
  ResinContainerPlugin \
  Resin2ContainerPlugin \
  ApusicContainerPlugin \
  SpringMvcContainerPlugin \
  SpringWebFluxContainerPlugin \
  NettyContainerPlugin \
  JavaAgentContainerPlugin \
  TomcatExtContainerPlugin \
  JettyExtContainerPlugin \
  JavaRpcContainerPlugin \
  JavaSchedulerContainerPlugin
do
  compile_java_single "$javac8" "1.5" "runtimes/plugins/java_container/java/${jc_cls}.java" "$dist_dir/plugins/${jc_cls}.class"
done
compile_java_single "$javac8" "1.5" "runtimes/plugins/priv_core/java/PrivCorePlugin.java" "$dist_dir/plugins/PrivCorePlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/linux_priv_audit/java/LinuxPrivAuditPlugin.java" "$dist_dir/plugins/LinuxPrivAuditPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/archive_pack/java/ArchivePackPlugin.java" "$dist_dir/plugins/ArchivePackPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/http_download/java/HttpDownloadPlugin.java" "$dist_dir/plugins/HttpDownloadPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/memory_dump/java/MemoryDumpPlugin.java" "$dist_dir/plugins/MemoryDumpPlugin.class"
for ji_cls in \
  JavaInspectorProbePlugin \
  JavaInspectorThreadsPlugin \
  JavaInspectorObjectsPlugin \
  JavaInspectorClassesPlugin \
  JavaInspectorClassloadersPlugin
do
  compile_java_single "$javac8" "1.5" "runtimes/plugins/java_inspector/java/${ji_cls}.java" "$dist_dir/plugins/${ji_cls}.class"
done
compile_java_single "$javac8" "1.5" "runtimes/plugins/bytecode_loader/java/BytecodeLoaderPlugin.java" "$dist_dir/plugins/BytecodeLoaderPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/shiro_key/java/ShiroKeyPlugin.java" "$dist_dir/plugins/ShiroKeyPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/desktop_screenshot/java/DesktopScreenshotPlugin.java" "$dist_dir/plugins/DesktopScreenshotPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/java_code_exec/java/JavaCodeExecHostPlugin.java" "$dist_dir/codeexec/JavaCodeExecHostPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/java_code_exec/java/JavaCodeExecRunnerPlugin.java" "$dist_dir/codeexec/JavaCodeExecRunnerPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/java_code_exec/java/JavaCodeExecJarHostPlugin.java" "$dist_dir/codeexec/JavaCodeExecJarHostPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/java_code_exec/java/JavaCodeExecJnaAdapterPlugin.java" "$dist_dir/codeexec/JavaCodeExecJnaAdapterPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/java_code_exec/java/JavaCodeExecFfmAdapterPlugin.java" "$dist_dir/codeexec/JavaCodeExecFfmAdapterPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/java_code_exec/java/JavaCodeExecInstrumentPlugin.java" "$dist_dir/codeexec/JavaCodeExecInstrumentPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/java_code_exec/java/JavaCodeExecSecretsPlugin.java" "$dist_dir/codeexec/JavaCodeExecSecretsPlugin.class"
compile_java_single "$javac8" "1.5" "runtimes/plugins/java_code_exec/java/JavaCodeExecNativeHelperPlugin.java" "$dist_dir/codeexec/JavaCodeExecNativeHelperPlugin.class"

# 1b. Build JDK 8 (major 52.0) and JDK 11 (major 55.0) specialized Java business plugin variants
compile_java_single "$modern_javac" "8"  "runtimes/plugins/fs_manager/java/FsManagerPlugin_j8_unix.java"  "$dist_dir/plugins/FsManagerPlugin_j8_unix.class"
compile_java_single "$modern_javac" "8"  "runtimes/plugins/fs_manager/java/FsManagerPlugin_j8_win.java"   "$dist_dir/plugins/FsManagerPlugin_j8_win.class"

compile_java_single "$modern_javac" "8"  "runtimes/plugins/cmd_exec/java/CmdExecPlugin_j8_unix.java"  "$dist_dir/plugins/CmdExecPlugin_j8_unix.class"
compile_java_single "$modern_javac" "8"  "runtimes/plugins/cmd_exec/java/CmdExecPlugin_j8_win.java"   "$dist_dir/plugins/CmdExecPlugin_j8_win.class"
compile_java_single "$modern_javac" "11" "runtimes/plugins/cmd_exec/java/CmdExecPlugin_j11_unix.java" "$dist_dir/plugins/CmdExecPlugin_j11_unix.class"
compile_java_single "$modern_javac" "11" "runtimes/plugins/cmd_exec/java/CmdExecPlugin_j11_win.java"  "$dist_dir/plugins/CmdExecPlugin_j11_win.class"

compile_java_single "$modern_javac" "8"  "runtimes/plugins/http_repeater/java/HttpRepeaterPlugin_j8.java"  "$dist_dir/plugins/HttpRepeaterPlugin_j8.class"

compile_java_single "$modern_javac" "8"  "runtimes/plugins/proc_net/java/ProcNetPlugin_j8_linux.java"  "$dist_dir/plugins/ProcNetPlugin_j8_linux.class"
compile_java_single "$modern_javac" "8"  "runtimes/plugins/proc_net/java/ProcNetPlugin_j8_unix.java"   "$dist_dir/plugins/ProcNetPlugin_j8_unix.class"
compile_java_single "$modern_javac" "8"  "runtimes/plugins/proc_net/java/ProcNetPlugin_j8_win.java"    "$dist_dir/plugins/ProcNetPlugin_j8_win.class"
compile_java_single "$modern_javac" "11" "runtimes/plugins/proc_net/java/ProcNetPlugin_j11_linux.java" "$dist_dir/plugins/ProcNetPlugin_j11_linux.class"
compile_java_single "$modern_javac" "11" "runtimes/plugins/proc_net/java/ProcNetPlugin_j11_unix.java"  "$dist_dir/plugins/ProcNetPlugin_j11_unix.class"
compile_java_single "$modern_javac" "11" "runtimes/plugins/proc_net/java/ProcNetPlugin_j11_win.java"   "$dist_dir/plugins/ProcNetPlugin_j11_win.class"

# 2. Export Java host stream bridges, slim JNA platform JARs, and build .NET connectors + baseline/modern plugins
mkdir -p "$work_dir/java-bridges"
gradle_java_home="${JAVA_HOME:-}"
if [[ -z "$gradle_java_home" && -x /usr/libexec/java_home ]]; then
  gradle_java_home="$(/usr/libexec/java_home -v 17 2>/dev/null || true)"
fi
(
  cd runtimes/javagen-cli
  if [[ -n "$gradle_java_home" ]]; then
    export JAVA_HOME="$gradle_java_home"
  fi
  ./gradlew exportStreamBridges exportSlimJnaAssets --offline --console=plain -PstreamBridgeOut="$work_dir/java-bridges" -PslimJnaOut="$repo_root/$dist_dir/codeexec/jna" \
    || ./gradlew exportStreamBridges exportSlimJnaAssets --console=plain -PstreamBridgeOut="$work_dir/java-bridges" -PslimJnaOut="$repo_root/$dist_dir/codeexec/jna"
)
cp "$work_dir/java-bridges/ServletStreamBridge.class" "$work_dir/java-bridges/ServletStreamBridge_j8.class" \
  "$work_dir/java-bridges/JakartaServletStreamBridge.class" \
  "$work_dir/java-bridges/WebFluxStreamBridge.class" "$work_dir/java-bridges/NettyStreamBridge.class" "$dist_dir/mux/"

read -r -d '' build_all_dotnet_script <<'DOTNET_BUILD_EOF' || true
work_dir="$1"
dist_dir="$2"
dotnet build runtimes/connectors/dotnet/NoOneConnector.csproj -c Release -o "$work_dir/dotnet-conn" -nologo -v quiet
dotnet build runtimes/connectors/dotnet/NoOneConnectorModern.csproj -c Release -o "$work_dir/dotnet-conn-net8" -nologo -v quiet
if [ ! -f "$work_dir/dotnet-conn/NoOneConnector.dll" ] || [ ! -f "$work_dir/dotnet-conn-net8/NoOneConnector_net8.dll" ]; then
  echo 'Failed to build net35/net8 NoOneConnector DLLs.' >&2
  exit 1
fi
dotnet build runtimes/connectors/dotnet/mux/NoOneMuxEngine.csproj -c Release -o "$work_dir/dotnet-mux" -nologo -v quiet
dotnet build runtimes/connectors/dotnet/mux/NoOneMuxEngineModern.csproj -c Release -o "$work_dir/dotnet-mux-net8" -nologo -v quiet
dotnet build runtimes/connectors/dotnet/bridge/DotNetCoreStreamBridge.csproj -c Release -o "$work_dir/dotnet-bridge" -nologo -v quiet
if [ ! -f "$work_dir/dotnet-mux/NoOneMuxEngine.dll" ] || [ ! -f "$work_dir/dotnet-mux-net8/NoOneMuxEngine_net8.dll" ] || [ ! -f "$work_dir/dotnet-bridge/DotNetCoreStreamBridge.dll" ]; then
  echo 'Failed to build .NET stream extensions.' >&2
  exit 1
fi
mv "$work_dir/dotnet-conn/NoOneConnector.dll" "$dist_dir/NoOneConnector.dll"
mv "$work_dir/dotnet-conn-net8/NoOneConnector_net8.dll" "$dist_dir/NoOneConnector_net8.dll"
mv "$work_dir/dotnet-mux/NoOneMuxEngine.dll" "$dist_dir/mux/NoOneMuxEngine.dll"
mv "$work_dir/dotnet-mux-net8/NoOneMuxEngine_net8.dll" "$dist_dir/mux/NoOneMuxEngine_net8.dll"
mv "$work_dir/dotnet-bridge/DotNetCoreStreamBridge.dll" "$dist_dir/mux/DotNetCoreStreamBridge.dll"

build_dotnet_plugin() {
  csproj="$1"
  asm_name="$2"
  variant_os="$3"
  out_file="$4"
  stage_out="$work_dir/dotnet-out/$asm_name"
  stage_obj="$work_dir/dotnet-obj/$asm_name/"
  if [ -n "$variant_os" ]; then
    dotnet build "$csproj" -c Release -o "$stage_out" -p:AssemblyName="$asm_name" -p:BaseIntermediateOutputPath="$stage_obj" -p:VariantOS="$variant_os" -nologo -v quiet
  else
    dotnet build "$csproj" -c Release -o "$stage_out" -p:AssemblyName="$asm_name" -p:BaseIntermediateOutputPath="$stage_obj" -nologo -v quiet
  fi
  if [ ! -f "$stage_out/$asm_name.dll" ]; then
    echo "Failed to build $asm_name.dll from $csproj." >&2
    exit 1
  fi
  mv "$stage_out/$asm_name.dll" "$out_file"
}

# 2a. .NET Framework 3.5 universal baseline plugins
build_dotnet_plugin "runtimes/plugins/diag_sys_info/dotnet/DiagSysInfoPlugin.csproj" "DiagSysInfoPlugin" "" "$dist_dir/plugins/DiagSysInfoPlugin.dll"
build_dotnet_plugin "runtimes/plugins/fs_manager/dotnet/FsManagerPlugin.csproj"     "FsManagerPlugin"   "" "$dist_dir/plugins/FsManagerPlugin.dll"
build_dotnet_plugin "runtimes/plugins/cmd_exec/dotnet/CmdExecPlugin.csproj"         "CmdExecPlugin"     "" "$dist_dir/plugins/CmdExecPlugin.dll"
build_dotnet_plugin "runtimes/plugins/port_scan/dotnet/PortScanPlugin.csproj"       "PortScanPlugin"    "" "$dist_dir/plugins/PortScanPlugin.dll"
build_dotnet_plugin "runtimes/plugins/recon/dotnet/ReconPlugin.csproj"              "ReconPlugin"       "" "$dist_dir/plugins/ReconPlugin.dll"
build_dotnet_plugin "runtimes/plugins/proc_net/dotnet/ProcNetPlugin.csproj"         "ProcNetPlugin"     "" "$dist_dir/plugins/ProcNetPlugin.dll"
build_dotnet_plugin "runtimes/plugins/http_repeater/dotnet/HttpRepeaterPlugin.csproj" "HttpRepeaterPlugin" "" "$dist_dir/plugins/HttpRepeaterPlugin.dll"
build_dotnet_plugin "runtimes/plugins/db_manager/dotnet/DbManagerPlugin.csproj"       "DbManagerPlugin"    "" "$dist_dir/plugins/DbManagerPlugin.dll"
build_dotnet_plugin "runtimes/plugins/db_inspector/dotnet/DbInspectorPlugin.csproj"   "DbInspectorPlugin"  "" "$dist_dir/plugins/DbInspectorPlugin.dll"
build_dotnet_plugin "runtimes/plugins/archive_pack/dotnet/ArchivePackPlugin.csproj"   "ArchivePackPlugin"  "" "$dist_dir/plugins/ArchivePackPlugin.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_container/dotnet/DotNetContainerProbePlugin.csproj" "DotNetContainerProbePlugin" "" "$dist_dir/plugins/DotNetContainerProbePlugin.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_container/dotnet/DotNetContainerAspNetFrameworkPlugin.csproj" "DotNetContainerAspNetFrameworkPlugin" "" "$dist_dir/plugins/DotNetContainerAspNetFrameworkPlugin.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_container/dotnet/DotNetContainerMvcPlugin.csproj" "DotNetContainerMvcPlugin" "" "$dist_dir/plugins/DotNetContainerMvcPlugin.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_container/dotnet/DotNetContainerAspNetCorePlugin.csproj" "DotNetContainerAspNetCorePlugin" "" "$dist_dir/plugins/DotNetContainerAspNetCorePlugin.dll"
build_dotnet_plugin "runtimes/plugins/http_download/dotnet/HttpDownloadPlugin.csproj" "HttpDownloadPlugin" "" "$dist_dir/plugins/HttpDownloadPlugin.dll"
build_dotnet_plugin "runtimes/plugins/desktop_screenshot/dotnet/DesktopScreenshotPlugin.csproj" "DesktopScreenshotPlugin" "" "$dist_dir/plugins/DesktopScreenshotPlugin.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_config_audit/dotnet/DotNetConfigAuditPlugin.csproj" "DotNetConfigAuditPlugin" "" "$dist_dir/plugins/DotNetConfigAuditPlugin.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_assembly/dotnet/DotNetAssemblyPlugin.csproj" "DotNetAssemblyPlugin" "" "$dist_dir/plugins/DotNetAssemblyPlugin.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_snippet/dotnet/DotNetSnippetPlugin.csproj" "DotNetSnippetPlugin" "" "$dist_dir/plugins/DotNetSnippetPlugin.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_interop/dotnet/DotNetInteropPlugin.csproj" "DotNetInteropPlugin" "" "$dist_dir/plugins/DotNetInteropPlugin.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_bundle/dotnet/DotNetBundlePlugin.csproj" "DotNetBundlePlugin" "" "$dist_dir/plugins/DotNetBundlePlugin.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_native_helper/dotnet/DotNetNativeHelperPlugin.csproj" "DotNetNativeHelperPlugin" "" "$dist_dir/codeexec/DotNetNativeHelperPlugin.dll"

# 2b. .NET 8 OS-targeted modern business plugins
build_dotnet_plugin "runtimes/plugins/fs_manager/dotnet/FsManagerPluginModern.csproj" "FsManagerPlugin_net8_unix" "unix"    "$dist_dir/plugins/FsManagerPlugin_net8_unix.dll"
build_dotnet_plugin "runtimes/plugins/fs_manager/dotnet/FsManagerPluginModern.csproj" "FsManagerPlugin_net8_win"  "windows" "$dist_dir/plugins/FsManagerPlugin_net8_win.dll"

build_dotnet_plugin "runtimes/plugins/cmd_exec/dotnet/CmdExecPluginModern.csproj" "CmdExecPlugin_net8_unix" "unix"    "$dist_dir/plugins/CmdExecPlugin_net8_unix.dll"
build_dotnet_plugin "runtimes/plugins/cmd_exec/dotnet/CmdExecPluginModern.csproj" "CmdExecPlugin_net8_win"  "windows" "$dist_dir/plugins/CmdExecPlugin_net8_win.dll"

build_dotnet_plugin "runtimes/plugins/port_scan/dotnet/PortScanPluginModern.csproj" "PortScanPlugin_net8" "universal" "$dist_dir/plugins/PortScanPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/recon/dotnet/ReconPluginModern.csproj"       "ReconPlugin_net8"   "universal" "$dist_dir/plugins/ReconPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/http_repeater/dotnet/HttpRepeaterPluginModern.csproj" "HttpRepeaterPlugin_net8" "universal" "$dist_dir/plugins/HttpRepeaterPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/db_manager/dotnet/DbManagerPluginModern.csproj" "DbManagerPlugin_net8" "universal" "$dist_dir/plugins/DbManagerPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/db_inspector/dotnet/DbInspectorPluginModern.csproj" "DbInspectorPlugin_net8" "universal" "$dist_dir/plugins/DbInspectorPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/archive_pack/dotnet/ArchivePackPluginModern.csproj" "ArchivePackPlugin_net8" "universal" "$dist_dir/plugins/ArchivePackPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_container/dotnet/DotNetContainerProbePluginModern.csproj" "DotNetContainerProbePlugin_net8" "universal" "$dist_dir/plugins/DotNetContainerProbePlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_container/dotnet/DotNetContainerAspNetFrameworkPluginModern.csproj" "DotNetContainerAspNetFrameworkPlugin_net8" "universal" "$dist_dir/plugins/DotNetContainerAspNetFrameworkPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_container/dotnet/DotNetContainerMvcPluginModern.csproj" "DotNetContainerMvcPlugin_net8" "universal" "$dist_dir/plugins/DotNetContainerMvcPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_container/dotnet/DotNetContainerAspNetCorePluginModern.csproj" "DotNetContainerAspNetCorePlugin_net8" "universal" "$dist_dir/plugins/DotNetContainerAspNetCorePlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/http_download/dotnet/HttpDownloadPluginModern.csproj" "HttpDownloadPlugin_net8" "universal" "$dist_dir/plugins/HttpDownloadPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/desktop_screenshot/dotnet/DesktopScreenshotPluginModern.csproj" "DesktopScreenshotPlugin_net8_win" "windows" "$dist_dir/plugins/DesktopScreenshotPlugin_net8_win.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_config_audit/dotnet/DotNetConfigAuditPluginModern.csproj" "DotNetConfigAuditPlugin_net8" "universal" "$dist_dir/plugins/DotNetConfigAuditPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_assembly/dotnet/DotNetAssemblyPluginModern.csproj" "DotNetAssemblyPlugin_net8" "universal" "$dist_dir/plugins/DotNetAssemblyPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_snippet/dotnet/DotNetSnippetPluginModern.csproj" "DotNetSnippetPlugin_net8" "universal" "$dist_dir/plugins/DotNetSnippetPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_interop/dotnet/DotNetInteropPluginModern.csproj" "DotNetInteropPlugin_net8" "universal" "$dist_dir/plugins/DotNetInteropPlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_bundle/dotnet/DotNetBundlePluginModern.csproj" "DotNetBundlePlugin_net8" "universal" "$dist_dir/plugins/DotNetBundlePlugin_net8.dll"
build_dotnet_plugin "runtimes/plugins/dotnet_native_helper/dotnet/DotNetNativeHelperPluginModern.csproj" "DotNetNativeHelperPlugin_net8" "universal" "$dist_dir/codeexec/DotNetNativeHelperPlugin_net8.dll"

build_dotnet_plugin "runtimes/plugins/proc_net/dotnet/ProcNetPluginModern.csproj" "ProcNetPlugin_net8_linux" "linux"   "$dist_dir/plugins/ProcNetPlugin_net8_linux.dll"
build_dotnet_plugin "runtimes/plugins/proc_net/dotnet/ProcNetPluginModern.csproj" "ProcNetPlugin_net8_unix"  "unix"    "$dist_dir/plugins/ProcNetPlugin_net8_unix.dll"
build_dotnet_plugin "runtimes/plugins/proc_net/dotnet/ProcNetPluginModern.csproj" "ProcNetPlugin_net8_win"   "windows" "$dist_dir/plugins/ProcNetPlugin_net8_win.dll"

# 2c. Internal privilege runtime and Windows token-returning chain DLLs
build_dotnet_plugin "runtimes/plugins/priv_core/dotnet/PrivCorePlugin.csproj" "PrivCorePlugin" "" "$dist_dir/priv/PrivCorePlugin.dll"
build_dotnet_plugin "runtimes/plugins/priv_core/dotnet/PrivCorePluginModern.csproj" "PrivCorePlugin_net8_win" "windows" "$dist_dir/priv/PrivCorePlugin_net8_win.dll"
build_dotnet_plugin "runtimes/plugins/priv_chains/windows/EfsChain.csproj" "PrivChainEfs" "" "$dist_dir/priv/PrivChainEfs.dll"
build_dotnet_plugin "runtimes/plugins/priv_chains/windows/PrintChain.csproj" "PrivChainPrint" "" "$dist_dir/priv/PrivChainPrint.dll"
build_dotnet_plugin "runtimes/plugins/priv_chains/windows/AppxChain.csproj" "PrivChainAppx" "" "$dist_dir/priv/PrivChainAppx.dll"
DOTNET_BUILD_EOF

if command -v dotnet >/dev/null 2>&1; then
  sh -ceu "$build_all_dotnet_script" _ "$work_dir" "$dist_dir"
elif command -v docker >/dev/null 2>&1; then
  docker run --rm \
    -v noone-dotnet-nuget-cache:/root/.nuget/packages \
    -v "$repo_root:/repo" \
    -v "$work_dir:$work_dir" \
    -w /repo \
    mcr.microsoft.com/dotnet/sdk:8.0-alpine \
    sh -ceu "$build_all_dotnet_script" _ "$work_dir" "$dist_dir"
else
  echo 'Neither dotnet nor docker is available to build .NET connector/plugin assets.' >&2
  exit 1
fi

check_asset_size() {
  local path="$1"
  local limit="$2"
  local size
  size="$(wc -c < "$path" | tr -d ' ')"
  if (( size > limit )); then
    echo "$path is $size bytes, exceeds the $limit byte limit." >&2
    exit 1
  fi
}
check_asset_size "$dist_dir/NoOneConnector.class" 28672
check_asset_size "$dist_dir/NoOneConnector_j8.class" 28672
check_asset_size "$dist_dir/NoOneConnector.dll" 44032
check_asset_size "$dist_dir/NoOneConnector_net8.dll" 44032
check_asset_size "$dist_dir/priv/PrivCorePlugin.dll" 131072
check_asset_size "$dist_dir/priv/PrivCorePlugin_net8_win.dll" 131072
check_asset_size "$dist_dir/priv/PrivChainEfs.dll" 49152
check_asset_size "$dist_dir/priv/PrivChainPrint.dll" 49152
check_asset_size "$dist_dir/priv/PrivChainAppx.dll" 49152
for ce_bin in "$dist_dir"/codeexec/*.class; do
  check_asset_size "$ce_bin" 262144
done
for ce_bin in "$dist_dir"/codeexec/*.dll; do
  check_asset_size "$ce_bin" 262144
done
if [[ ! -f "$dist_dir/native_helper/SHA256SUMS" ]]; then
  echo "Missing $dist_dir/native_helper/SHA256SUMS; run ./packaging/scripts/build-native-helper.sh first." >&2
  exit 1
fi
for jc_bin in "$dist_dir"/plugins/*Container*Plugin.class; do
  check_asset_size "$jc_bin" 28672
done

# 3. Stage script connectors & all PHP / Node.js / Classic ASP plugin variants into internal/assets/dist/
cp runtimes/connectors/dotnet/NoOneConnector.ashx "$dist_dir/NoOneConnector.ashx"
cp runtimes/connectors/php/NoOneConnector.php "$dist_dir/NoOneConnector.php"
cp runtimes/connectors/node/NoOneConnector.js "$dist_dir/NoOneConnector.js"
cp runtimes/connectors/node/mux/node_mux_ext.js "$dist_dir/mux/node_mux_ext.js"
awk '/^\/\/ BEGIN INSTALLED COLLECTOR$/ {print; print "function nnepInstalledCollector(action, ctx) {"; while ((getline line < "runtimes/plugins/diag_sys_info/asp/diag_sys_info.asp.js") > 0) print line; print "}"; next} {print}' \
  runtimes/connectors/asp/NoOneConnector.asp > "$dist_dir/NoOneConnector.asp"

for f in \
  runtimes/plugins/diag_sys_info/php/diag_sys_info.php \
  runtimes/plugins/diag_sys_info/node/diag_sys_info.js \
  runtimes/plugins/diag_sys_info/asp/diag_sys_info.asp.js \
  runtimes/plugins/fs_manager/php/fs_manager.php \
  runtimes/plugins/fs_manager/php/fs_manager_php8_unix.php \
  runtimes/plugins/fs_manager/php/fs_manager_php8_win.php \
  runtimes/plugins/fs_manager/node/fs_manager.js \
  runtimes/plugins/fs_manager/node/fs_manager_node20_unix.js \
  runtimes/plugins/fs_manager/node/fs_manager_node20_win.js \
  runtimes/plugins/cmd_exec/php/cmd_exec.php \
  runtimes/plugins/cmd_exec/php/cmd_exec_php8_unix.php \
  runtimes/plugins/cmd_exec/php/cmd_exec_php8_win.php \
  runtimes/plugins/cmd_exec/node/cmd_exec.js \
  runtimes/plugins/cmd_exec/node/cmd_exec_node20_unix.js \
  runtimes/plugins/cmd_exec/node/cmd_exec_node20_win.js \
  runtimes/plugins/port_scan/php/port_scan.php \
  runtimes/plugins/port_scan/node/port_scan.js \
  runtimes/plugins/port_scan/asp/port_scan.asp.js \
  runtimes/plugins/port_scan/asp/port_scan_js58_win.asp.js \
  runtimes/plugins/recon/php/recon.php \
  runtimes/plugins/recon/node/recon.js \
  runtimes/plugins/recon/asp/recon.asp.js \
  runtimes/plugins/recon/asp/recon_js58_win.asp.js \
  runtimes/plugins/proc_net/php/proc_net.php \
  runtimes/plugins/proc_net/php/proc_net_php8_linux.php \
  runtimes/plugins/proc_net/php/proc_net_php8_unix.php \
  runtimes/plugins/proc_net/php/proc_net_php8_win.php \
  runtimes/plugins/proc_net/node/proc_net.js \
  runtimes/plugins/proc_net/node/proc_net_node20_linux.js \
  runtimes/plugins/proc_net/node/proc_net_node20_unix.js \
  runtimes/plugins/proc_net/node/proc_net_node20_win.js \
  runtimes/plugins/proc_net/asp/proc_net.asp.js \
  runtimes/plugins/proc_net/asp/proc_net_js58_win.asp.js \
  runtimes/plugins/http_repeater/php/http_repeater.php \
  runtimes/plugins/http_repeater/node/http_repeater.js \
  runtimes/plugins/http_repeater/asp/http_repeater.asp.js \
  runtimes/plugins/db_manager/php/db_manager.php \
  runtimes/plugins/db_manager/node/db_manager.js \
  runtimes/plugins/db_manager/asp/db_manager.asp.js \
  runtimes/plugins/db_inspector/php/db_inspector.php \
  runtimes/plugins/db_inspector/node/db_inspector.js \
  runtimes/plugins/db_inspector/asp/db_inspector.asp.js \
  runtimes/plugins/archive_pack/php/archive_pack.php \
  runtimes/plugins/archive_pack/node/archive_pack.js \
  runtimes/plugins/http_download/php/http_download.php \
  runtimes/plugins/http_download/node/http_download.js
do
  cp "$f" "$dist_dir/plugins/$(basename "$f")"
done

for plugin_bin in "$dist_dir"/plugins/*; do
  check_asset_size "$plugin_bin" 262144
done

# 4. Record deterministic SHA-256 manifest of all connector, bridge, native helper & plugin sources for guardrail verification
LC_ALL=C find runtimes/connectors runtimes/plugins runtimes/native runtimes/javagen-cli/src/main/java/com/noone/javagen/bridge -type f \( -name '*.java' -o -name '*.cs' -o -name '*.csproj' -o -name '*.ashx' -o -name '*.php' -o -name '*.js' -o -name '*.asp' -o -name '*.py' -o -name '*.sh' -o -name '*.c' -o -name '*.h' \) \
  ! -path '*/bin/*' ! -path '*/obj/*' | LC_ALL=C sort | xargs shasum -a 256 > "$dist_dir/sources.sha256"
LC_ALL=C find "$dist_dir/mux" -type f | LC_ALL=C sort | xargs shasum -a 256 >> "$dist_dir/sources.sha256"
LC_ALL=C find "$dist_dir/priv" -type f | LC_ALL=C sort | xargs shasum -a 256 >> "$dist_dir/sources.sha256"
LC_ALL=C find "$dist_dir/codeexec" -type f | LC_ALL=C sort | xargs shasum -a 256 >> "$dist_dir/sources.sha256"
LC_ALL=C find "$dist_dir/native_helper" -type f | LC_ALL=C sort | xargs shasum -a 256 >> "$dist_dir/sources.sha256"

echo "Built connectors & multi-variant plugins into $dist_dir/"
