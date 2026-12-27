#!/usr/bin/env bash
set -euo pipefail

out_dir="${ROSLYN_PACK_OUT_DIR:-$HOME/.noone/assets/dotnet-code-exec/roslyn-net8}"
mkdir -p "$out_dir"
out_dir="$(cd "$out_dir" && pwd)"

if ! command -v dotnet >/dev/null 2>&1; then
  echo "dotnet SDK is required to build roslyn-net8 pack" >&2
  exit 1
fi
if ! command -v python3 >/dev/null 2>&1; then
  echo "python3 is required to package deterministic roslyn-net8.zip" >&2
  exit 1
fi

work_dir="$(mktemp -d "$out_dir/.roslyn-pack-work.XXXXXX")"
trap 'rm -rf "$work_dir"' EXIT

cat > "$work_dir/RoslynPack.csproj" <<'EOF'
<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <OutputType>Library</OutputType>
    <CopyLocalLockFileAssemblies>true</CopyLocalLockFileAssemblies>
    <ProduceReferenceAssembly>false</ProduceReferenceAssembly>
    <DebugType>none</DebugType>
    <DebugSymbols>false</DebugSymbols>
  </PropertyGroup>
  <ItemGroup>
    <PackageReference Include="Microsoft.CodeAnalysis.CSharp" Version="4.8.0" />
  </ItemGroup>
</Project>
EOF

cat > "$work_dir/Placeholder.cs" <<'EOF'
internal static class _RoslynPackPlaceholder { }
EOF

echo "==> Publishing Microsoft.CodeAnalysis.CSharp 4.8.0 (net8.0)"
dotnet publish "$work_dir/RoslynPack.csproj" -c Release -o "$work_dir/publish" -nologo -v quiet

dll_dir="$work_dir/dlls"
mkdir -p "$dll_dir"
for dll in "$work_dir/publish"/*.dll; do
  [ -f "$dll" ] || continue
  base="$(basename "$dll")"
  if [[ "$base" == "RoslynPack.dll" ]]; then
    continue
  fi
  cp "$dll" "$dll_dir/$base"
done

if [[ -z "$(ls -A "$dll_dir")" ]]; then
  echo "No Roslyn assemblies found in publish output" >&2
  exit 1
fi

stage_dir="$work_dir/stage"
mkdir -p "$stage_dir"
zip_path="$stage_dir/roslyn-net8.zip"
manifest_path="$stage_dir/manifest.json"
sums_path="$stage_dir/SHA256SUMS"

python3 - "$dll_dir" "$zip_path" "$manifest_path" <<'PY'
import hashlib
import json
import pathlib
import sys
import zipfile

dll_dir = pathlib.Path(sys.argv[1])
zip_path = pathlib.Path(sys.argv[2])
manifest_path = pathlib.Path(sys.argv[3])

dlls = sorted(p for p in dll_dir.iterdir() if p.is_file() and p.suffix.lower() == ".dll")
assemblies = []
with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=9) as zf:
    for p in dlls:
        data = p.read_bytes()
        zi = zipfile.ZipInfo(filename=p.name, date_time=(2024, 1, 1, 0, 0, 0))
        zi.compress_type = zipfile.ZIP_DEFLATED
        zi.external_attr = 0o644 << 16
        zf.writestr(zi, data)
        assemblies.append({
            "filename": p.name,
            "size": len(data),
            "sha256": hashlib.sha256(data).hexdigest(),
        })

zip_bytes = zip_path.read_bytes()
manifest = {
    "schema_version": 1,
    "package": "Microsoft.CodeAnalysis.CSharp",
    "version": "4.8.0",
    "license": "MIT",
    "target_framework": "net8.0",
    "filename": zip_path.name,
    "size": len(zip_bytes),
    "sha256": hashlib.sha256(zip_bytes).hexdigest(),
    "assembly_count": len(assemblies),
    "assemblies": assemblies,
}
manifest_path.write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
PY

(
  cd "$stage_dir"
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 roslyn-net8.zip > "$sums_path"
  else
    sha256sum roslyn-net8.zip > "$sums_path"
  fi
)

mv -f "$zip_path" "$out_dir/roslyn-net8.zip"
mv -f "$manifest_path" "$out_dir/manifest.json"
mv -f "$sums_path" "$out_dir/SHA256SUMS"

ls -lh "$out_dir"
echo "==> Built Roslyn pack into $out_dir"
