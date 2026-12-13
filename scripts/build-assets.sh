#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$repo_root"

jdk_bin="${JDK8_HOME:+$JDK8_HOME/bin/}"
if [[ -z "$jdk_bin" && -x /usr/libexec/java_home ]]; then
  jdk8=$(/usr/libexec/java_home -v 1.8 2>/dev/null || true)
  if [[ -n "$jdk8" ]]; then
    jdk_bin="$jdk8/bin/"
  fi
fi
javac="${jdk_bin}javac"

work_dir=$(mktemp -d)
trap 'rm -rf "$work_dir"' EXIT

# 1. Build Java single .class connector + plugins (1.5 / major 49.0)
mkdir -p "$work_dir/java-conn" "$work_dir/java-diag" "$work_dir/java-fs" "$work_dir/java-cmd"
"$javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-conn" connectors/java/NoOneConnector.java
classes=("$work_dir/java-conn"/*.class)
if [[ ${#classes[@]} -ne 1 || ! -f "$work_dir/java-conn/NoOneConnector.class" ]]; then
  echo 'The Java connector must compile to NoOneConnector.class alone.' >&2
  exit 1
fi

"$javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-diag" plugins/diag_sys_info/java/DiagSysInfoPlugin.java
diag_classes=("$work_dir/java-diag"/*.class)
if [[ ${#diag_classes[@]} -ne 1 || ! -f "$work_dir/java-diag/DiagSysInfoPlugin.class" ]]; then
  echo 'DiagSysInfoPlugin must compile to DiagSysInfoPlugin.class alone.' >&2
  exit 1
fi

"$javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-fs" plugins/fs_manager/java/FsManagerPlugin.java
fs_classes=("$work_dir/java-fs"/*.class)
if [[ ${#fs_classes[@]} -ne 1 || ! -f "$work_dir/java-fs/FsManagerPlugin.class" ]]; then
  echo 'FsManagerPlugin must compile to FsManagerPlugin.class alone.' >&2
  exit 1
fi

"$javac" -g:none -source 1.5 -target 1.5 -d "$work_dir/java-cmd" plugins/cmd_exec/java/CmdExecPlugin.java
cmd_classes=("$work_dir/java-cmd"/*.class)
if [[ ${#cmd_classes[@]} -ne 1 || ! -f "$work_dir/java-cmd/CmdExecPlugin.class" ]]; then
  echo 'CmdExecPlugin must compile to CmdExecPlugin.class alone.' >&2
  exit 1
fi

# 2. Build .NET Framework 3.5 (CLR 2.0 / C# 3.0) single .dll connector + plugins
dotnet build connectors/dotnet/NoOneConnector.csproj -c Release -o "$work_dir/dotnet-conn" -nologo -v quiet
if [[ ! -f "$work_dir/dotnet-conn/NoOneConnector.dll" ]]; then
  echo 'Failed to build single net35 NoOneConnector.dll.' >&2
  exit 1
fi
dotnet build plugins/diag_sys_info/dotnet/DiagSysInfoPlugin.csproj -c Release -o "$work_dir/dotnet-diag" -nologo -v quiet
dotnet build plugins/fs_manager/dotnet/FsManagerPlugin.csproj -c Release -o "$work_dir/dotnet-fs" -nologo -v quiet
dotnet build plugins/cmd_exec/dotnet/CmdExecPlugin.csproj -c Release -o "$work_dir/dotnet-cmd" -nologo -v quiet

# 3. Stage all release connector & plugin artifacts into internal/assets/dist/
dist_dir="internal/assets/dist"
mkdir -p "$dist_dir/plugins"

mv "$work_dir/java-conn/NoOneConnector.class" "$dist_dir/NoOneConnector.class"
mv "$work_dir/dotnet-conn/NoOneConnector.dll" "$dist_dir/NoOneConnector.dll"
cp connectors/dotnet/NoOneConnector.ashx "$dist_dir/NoOneConnector.ashx"
cp connectors/php/NoOneConnector.php "$dist_dir/NoOneConnector.php"
cp connectors/node/NoOneConnector.js "$dist_dir/NoOneConnector.js"
awk '/^\/\/ BEGIN INSTALLED COLLECTOR$/ {print; print "function nnepInstalledCollector(action, ctx) {"; while ((getline line < "plugins/diag_sys_info/asp/diag_sys_info.asp.js") > 0) print line; print "}"; next} {print}' \
  connectors/asp/NoOneConnector.asp > "$dist_dir/NoOneConnector.asp"

mv "$work_dir/java-diag/DiagSysInfoPlugin.class" "$dist_dir/plugins/DiagSysInfoPlugin.class"
mv "$work_dir/dotnet-diag/DiagSysInfoPlugin.dll" "$dist_dir/plugins/DiagSysInfoPlugin.dll"
cp plugins/diag_sys_info/php/diag_sys_info.php "$dist_dir/plugins/diag_sys_info.php"
cp plugins/diag_sys_info/node/diag_sys_info.js "$dist_dir/plugins/diag_sys_info.js"
cp plugins/diag_sys_info/asp/diag_sys_info.asp.js "$dist_dir/plugins/diag_sys_info.asp.js"

mv "$work_dir/java-fs/FsManagerPlugin.class" "$dist_dir/plugins/FsManagerPlugin.class"
mv "$work_dir/dotnet-fs/FsManagerPlugin.dll" "$dist_dir/plugins/FsManagerPlugin.dll"
cp plugins/fs_manager/php/fs_manager.php "$dist_dir/plugins/fs_manager.php"
cp plugins/fs_manager/node/fs_manager.js "$dist_dir/plugins/fs_manager.js"

mv "$work_dir/java-cmd/CmdExecPlugin.class" "$dist_dir/plugins/CmdExecPlugin.class"
mv "$work_dir/dotnet-cmd/CmdExecPlugin.dll" "$dist_dir/plugins/CmdExecPlugin.dll"
cp plugins/cmd_exec/php/cmd_exec.php "$dist_dir/plugins/cmd_exec.php"
cp plugins/cmd_exec/node/cmd_exec.js "$dist_dir/plugins/cmd_exec.js"

# 4. Record deterministic SHA-256 manifest of all connector & plugin sources for guardrail verification
LC_ALL=C find connectors plugins -type f \( -name '*.java' -o -name '*.cs' -o -name '*.csproj' -o -name '*.ashx' -o -name '*.php' -o -name '*.js' -o -name '*.asp' \) \
  ! -path '*/bin/*' ! -path '*/obj/*' | LC_ALL=C sort | xargs shasum -a 256 > "$dist_dir/sources.sha256"

echo "Built connectors & plugins into $dist_dir/"
