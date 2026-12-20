param(
    [Parameter(Mandatory = $true)][string]$Archive,
    [string]$Root = 'C:\noone-lab'
)

$ErrorActionPreference = 'Stop'
$OutputEncoding = New-Object System.Text.UTF8Encoding($false)
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)

if (-not (Test-Path $Archive)) {
    throw ('host archive does not exist: ' + $Archive)
}
$destination = Join-Path $Root 'host\win-x64'
New-Item -ItemType Directory -Path (Join-Path $Root 'host') -Force | Out-Null
if (Test-Path $destination) {
    Remove-Item -Path $destination -Recurse -Force
}
New-Item -ItemType Directory -Path $destination -Force | Out-Null
Add-Type -AssemblyName System.IO.Compression.FileSystem
[IO.Compression.ZipFile]::ExtractToDirectory($Archive, $destination)

$result = [ordered]@{
    ok = $true
    destination = $destination
    files = @(Get-ChildItem -Path $destination -File | Select-Object -ExpandProperty Name)
}
Write-Output 'NOONE_LAB_RESULT_BEGIN'
$result | ConvertTo-Json -Depth 5
Write-Output 'NOONE_LAB_RESULT_END'
