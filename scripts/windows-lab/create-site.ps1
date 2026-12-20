param(
    [Parameter(Mandatory = $true)][string]$Name,
    [Parameter(Mandatory = $true)][int]$Port,
    [string]$Root = 'C:\noone-lab',
    [ValidateSet('v2.0', 'v4.0', 'none')][string]$ManagedRuntimeVersion = 'v4.0',
    [ValidateSet('', 'InProcess', 'OutOfProcess')][string]$HostingModel = '',
    [string]$HostSource = '',
    [string]$AspNetCoreEntry = 'NoOneIISPrivHost.dll'
)

$ErrorActionPreference = 'Stop'
$OutputEncoding = New-Object System.Text.UTF8Encoding($false)
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)

if ($Name -notmatch '^[A-Za-z0-9._-]+$') {
    throw 'site name contains unsupported characters'
}
if ($Port -lt 8081 -or $Port -gt 8092) {
    throw 'site port must be between 8081 and 8092'
}

$rootFull = [IO.Path]::GetFullPath($Root).TrimEnd('\')
$physicalPath = [IO.Path]::GetFullPath((Join-Path $rootFull ('sites\' + $Name))).TrimEnd('\')
if (-not $physicalPath.StartsWith($rootFull + '\sites\', [StringComparison]::OrdinalIgnoreCase)) {
    throw 'site path escaped the lab root'
}

$siteName = 'NoOneLab-' + $Name
$poolName = 'NoOneLab-' + $Name
$appcmd = Join-Path $env:WINDIR 'System32\inetsrv\appcmd.exe'
if (-not (Test-Path $appcmd)) {
    throw 'IIS appcmd.exe is unavailable'
}

function Get-AppPoolWorkers {
    param([string]$AppPoolName)
    return @(Get-WmiObject Win32_Process -Filter "Name='w3wp.exe'" -ErrorAction SilentlyContinue | Where-Object {
        $_.CommandLine -and $_.CommandLine.Contains('-ap "' + $AppPoolName + '"')
    })
}

function Stop-AppPoolWorkers {
    param([string]$AppPoolName)
    $deadline = (Get-Date).AddSeconds(15)
    while ((Get-AppPoolWorkers $AppPoolName).Count -gt 0 -and (Get-Date) -lt $deadline) {
        Start-Sleep -Milliseconds 250
    }
    foreach ($worker in (Get-AppPoolWorkers $AppPoolName)) {
        Stop-Process -Id ([int]$worker.ProcessId) -Force -ErrorAction SilentlyContinue
    }
    Start-Sleep -Milliseconds 500
}

function Remove-DirectoryContents {
    param([string]$Path)
    $deadline = (Get-Date).AddSeconds(30)
    while ($true) {
        try {
            foreach ($item in @(Get-ChildItem -LiteralPath $Path -Force -ErrorAction Stop)) {
                Remove-Item -LiteralPath $item.FullName -Recurse -Force -ErrorAction Stop
            }
            return
        } catch {
            if ((Get-Date) -ge $deadline) {
                throw
            }
            Start-Sleep -Milliseconds 500
        }
    }
}

& $appcmd set config /section:system.webServer/security/authentication/anonymousAuthentication '/userName:' '/password:' | Out-Null
if ($LASTEXITCODE -ne 0) {
    throw 'failed to configure IIS anonymous authentication'
}

& $appcmd stop site $siteName 2>$null | Out-Null
& $appcmd stop apppool $poolName 2>$null | Out-Null
& $appcmd delete site $siteName 2>$null | Out-Null
& $appcmd delete apppool $poolName 2>$null | Out-Null
Stop-AppPoolWorkers -AppPoolName $poolName

New-Item -ItemType Directory -Path $physicalPath -Force | Out-Null
Remove-DirectoryContents -Path $physicalPath
if ($HostSource -ne '') {
    $sourceFull = [IO.Path]::GetFullPath($HostSource).TrimEnd('\')
    if (-not $sourceFull.StartsWith($rootFull + '\', [StringComparison]::OrdinalIgnoreCase)) {
        throw 'host source path escaped the lab root'
    }
    if (-not (Test-Path $sourceFull)) {
        throw ('host source does not exist: ' + $sourceFull)
    }
    Copy-Item -Path (Join-Path $sourceFull '*') -Destination $physicalPath -Recurse -Force
}

New-Item -ItemType Directory -Path (Join-Path $physicalPath 'logs') -Force | Out-Null
Set-Content -Path (Join-Path $physicalPath 'business.txt') -Value 'business_ok=true' -Encoding ASCII

if ($HostingModel -ne '') {
    $webConfig = Join-Path $physicalPath 'web.config'
    $model = $HostingModel.ToLowerInvariant()
    $dotnetExe = Join-Path $env:ProgramFiles 'dotnet\dotnet.exe'
    $dotnetProcessPath = if (Test-Path -LiteralPath $dotnetExe) { $dotnetExe } else { 'dotnet' }
    if (Test-Path $webConfig) {
        [xml]$document = Get-Content -Path $webConfig -Raw
        $node = $document.SelectSingleNode('//system.webServer/aspNetCore')
        if ($null -eq $node) {
            throw 'published web.config does not contain system.webServer/aspNetCore'
        }
        $node.SetAttribute('processPath', $dotnetProcessPath)
        $node.SetAttribute('hostingModel', $model)
        $node.SetAttribute('stdoutLogEnabled', 'true')
        $node.SetAttribute('stdoutLogFile', '.\logs\stdout')
        $document.Save($webConfig)
    } else {
        $content = @"
<?xml version="1.0" encoding="utf-8"?>
<configuration>
  <location path="." inheritInChildApplications="false">
    <system.webServer>
      <handlers>
        <add name="aspNetCore" path="*" verb="*" modules="AspNetCoreModuleV2" resourceType="Unspecified" />
      </handlers>
      <aspNetCore processPath="$dotnetProcessPath" arguments=".\$AspNetCoreEntry" stdoutLogEnabled="true" stdoutLogFile=".\logs\stdout" hostingModel="$model" />
    </system.webServer>
  </location>
</configuration>
"@
        Set-Content -Path $webConfig -Value $content -Encoding UTF8
    }
}

$clr = ''
if ($ManagedRuntimeVersion -ne 'none') {
    $clr = $ManagedRuntimeVersion
}

& $appcmd add apppool "/name:$poolName" "/managedRuntimeVersion:$clr" '/managedPipelineMode:Integrated' | Out-Null
if ($LASTEXITCODE -ne 0) { throw ('failed to create application pool ' + $poolName) }
& $appcmd set apppool "/apppool.name:$poolName" '/processModel.identityType:ApplicationPoolIdentity' '/enable32BitAppOnWin64:false' | Out-Null
if ($LASTEXITCODE -ne 0) { throw ('failed to configure application pool ' + $poolName) }
& $appcmd add site "/name:$siteName" "/bindings:http/*:${Port}:" "/physicalPath:$physicalPath" | Out-Null
if ($LASTEXITCODE -ne 0) { throw ('failed to create site ' + $siteName) }
& $appcmd set app "$siteName/" "/applicationPool:$poolName" | Out-Null
if ($LASTEXITCODE -ne 0) { throw ('failed to bind application pool for site ' + $siteName) }

$poolAccount = 'IIS AppPool\' + $poolName
& icacls.exe $physicalPath /inheritance:r /Q | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'failed to disable ACL inheritance' }
foreach ($entry in @(
    '*S-1-5-18:(OI)(CI)F',
    '*S-1-5-32-544:(OI)(CI)F',
    '*S-1-5-32-568:(OI)(CI)RX',
    ($poolAccount + ':(OI)(CI)RX')
)) {
    & icacls.exe $physicalPath /grant:r $entry /T /C /Q | Out-Null
    if ($LASTEXITCODE -ne 0) { throw ('failed to grant ACL ' + $entry) }
}
& icacls.exe (Join-Path $physicalPath 'logs') /grant:r ($poolAccount + ':(OI)(CI)M') /T /C /Q | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'failed to grant log directory ACL' }

& $appcmd start apppool "/apppool.name:$poolName" 2>$null | Out-Null
& $appcmd start site "/site.name:$siteName" 2>$null | Out-Null

$result = [ordered]@{
    ok = $true
    site = $siteName
    app_pool = $poolName
    port = $Port
    physical_path = $physicalPath
    managed_runtime_version = if ($clr -eq '') { 'No Managed Code' } else { $clr }
    hosting_model = $HostingModel
}
Write-Output 'NOONE_LAB_RESULT_BEGIN'
$result | ConvertTo-Json -Depth 5
Write-Output 'NOONE_LAB_RESULT_END'
