param(
    [string]$Root = 'C:\noone-lab',
    [string]$HostingBundleUrl = 'https://builds.dotnet.microsoft.com/dotnet/aspnetcore/Runtime/8.0.34/dotnet-hosting-8.0.34-win.exe',
    [string]$HostingBundlePath = '',
    [string]$UtcNow = '',
    [switch]$InstallNetFx3,
    [switch]$SkipHostingBundle
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$OutputEncoding = New-Object System.Text.UTF8Encoding($false)
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)

$fatalErrors = New-Object System.Collections.ArrayList
$warnings = New-Object System.Collections.ArrayList
$pendingReboot = New-Object System.Collections.ArrayList
$appcmd = Join-Path $env:WINDIR 'System32\inetsrv\appcmd.exe'
$dotnetExe = Join-Path $env:ProgramFiles 'dotnet\dotnet.exe'
$sitesDir = Join-Path $Root 'sites'
$hostDir = Join-Path $Root 'host'
$logsDir = Join-Path $Root 'logs'
$firewallRule = 'NoOne Windows Lab IIS'

function Add-Error {
    param([string]$Message, [switch]$Fatal)
    if ($Fatal) {
        [void]$fatalErrors.Add($Message)
    } else {
        [void]$warnings.Add($Message)
    }
}

function Get-NetFx3State {
    try {
        $feature = Get-WindowsOptionalFeature -Online -FeatureName NetFx3 -ErrorAction Stop
        if ($null -ne $feature) { return [string]$feature.State }
    } catch {
    }
    try {
        $serverFeature = Get-WindowsFeature -Name NET-Framework-Core -ErrorAction Stop
        if ($null -eq $serverFeature) { return 'Missing' }
        if ($serverFeature.Installed) { return 'Enabled' }
        return 'Disabled'
    } catch {
        return 'Missing'
    }
}

function Get-DotNetRuntimes {
    if (-not (Test-Path $dotnetExe)) { return @() }
    try {
        return @(& $dotnetExe --list-runtimes 2>$null)
    } catch {
        return @()
    }
}

function Install-IisFeatures {
    $names = New-Object System.Collections.ArrayList
    foreach ($name in @(
        'Web-Server',
        'Web-WebServer',
        'Web-Common-Http',
        'Web-Default-Doc',
        'Web-Static-Content',
        'Web-Http-Errors',
        'Web-App-Dev',
        'Web-Net-Ext45',
        'Web-Asp-Net45',
        'Web-ISAPI-Ext',
        'Web-ISAPI-Filter',
        'Web-ASP',
        'Web-WebSockets',
        'Web-Mgmt-Tools'
    )) {
        [void]$names.Add($name)
    }
    if ((Get-NetFx3State) -eq 'Enabled') {
        [void]$names.Add('Web-Net-Ext')
        [void]$names.Add('Web-Asp-Net')
    }

    $available = @()
    foreach ($name in $names) {
        $feature = Get-WindowsFeature -Name $name -ErrorAction SilentlyContinue
        if ($null -ne $feature) { $available += $name }
    }
    if ($available.Count -eq 0) {
        throw 'No IIS Windows features are available'
    }

    $result = Install-WindowsFeature -Name $available -IncludeManagementTools
    if ($null -ne $result -and $null -ne $result.RestartNeeded -and $result.RestartNeeded) {
        [void]$pendingReboot.Add('IIS')
    }
    Start-Service W3SVC -ErrorAction Stop
}

function Install-NetFx3IfRequested {
    if (-not $InstallNetFx3) { return }
    if ((Get-NetFx3State) -eq 'Enabled') { return }
    $installed = $false
    try {
        $result = Enable-WindowsOptionalFeature -Online -FeatureName NetFx3 -All -NoRestart -ErrorAction Stop
        if ($null -ne $result -and $null -ne $result.RestartNeeded -and $result.RestartNeeded) {
            [void]$pendingReboot.Add('NetFx3')
        }
        $installed = $true
    } catch {
        $optionalError = $_.Exception.Message
        try {
            $result = Install-WindowsFeature -Name 'NET-Framework-Core' -Restart:$false -ErrorAction Stop
            if ($null -ne $result -and $null -ne $result.RestartNeeded -and $result.RestartNeeded) {
                [void]$pendingReboot.Add('NetFx3')
            }
            $installed = $true
        } catch {
            Add-Error ('netfx3: ' + $optionalError + '; ' + $_.Exception.Message)
        }
    }
    if ($installed -and (Get-NetFx3State) -ne 'Enabled') {
        Add-Error 'netfx3 installation completed without enabling NET-Framework-Core'
    }
}

function Install-HostingBundleIfRequested {
    $exitCode = $null
    $runtimesBefore = Get-DotNetRuntimes
    if ($SkipHostingBundle) {
        return [pscustomobject]@{ ExitCode = $exitCode; Runtimes = @($runtimesBefore) }
    }
    $hasAspNet8 = @($runtimesBefore | Where-Object { $_ -match '^Microsoft\.AspNetCore\.App 8\.' }).Count -gt 0
    if ($hasAspNet8) {
        return [pscustomobject]@{ ExitCode = $exitCode; Runtimes = @($runtimesBefore) }
    }

    $installer = Join-Path $logsDir 'dotnet-hosting-8.0.34-win.exe'
    try {
        if ($HostingBundlePath -ne '') {
            if (-not (Test-Path -LiteralPath $HostingBundlePath)) {
                throw ('hosting bundle does not exist: ' + $HostingBundlePath)
            }
            $installer = (Get-Item -LiteralPath $HostingBundlePath).FullName
        } else {
            [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
            if (-not (Test-Path -LiteralPath $installer) -or (Get-Item -LiteralPath $installer).Length -lt 10000000) {
                $client = New-Object System.Net.WebClient
                $client.Proxy = $null
                $client.Headers.Add('User-Agent', 'NoOneWindowsLab/1.0')
                try {
                    $task = $client.DownloadFileTaskAsync($HostingBundleUrl, $installer)
                    if (-not $task.Wait(300000)) {
                        $client.CancelAsync()
                        throw 'hosting bundle download timed out after 300 seconds'
                    }
                } finally {
                    $client.Dispose()
                }
            }
        }
        if (-not (Test-Path -LiteralPath $installer) -or (Get-Item -LiteralPath $installer).Length -lt 10000000) {
            throw 'downloaded hosting bundle is missing or too small'
        }
        $stream = [IO.File]::OpenRead($installer)
        try {
            $magic = New-Object byte[] 2
            [void]$stream.Read($magic, 0, 2)
        } finally {
            $stream.Dispose()
        }
        if ($magic[0] -ne 0x4D -or $magic[1] -ne 0x5A) {
            throw 'hosting bundle is not a Windows executable'
        }
        $logPath = Join-Path $logsDir 'dotnet-hosting-8.0.34-install.log'
        $proc = Start-Process -FilePath $installer -ArgumentList @('/install', '/quiet', '/norestart', '/log', $logPath) -Wait -PassThru
        $exitCode = $proc.ExitCode
        if ($proc.ExitCode -eq 3010) {
            [void]$pendingReboot.Add('HostingBundle')
        } elseif ($proc.ExitCode -ne 0) {
            Add-Error ('hosting bundle installer exited with ' + $proc.ExitCode)
        }
    } catch {
        Add-Error ('hosting bundle: ' + $_.Exception.Message)
    }
    return [pscustomobject]@{ ExitCode = $exitCode; Runtimes = @(Get-DotNetRuntimes) }
}

function Ensure-FirewallRule {
    & netsh.exe advfirewall firewall delete rule name=$firewallRule 2>$null | Out-Null
    & netsh.exe advfirewall firewall add rule name=$firewallRule dir=in action=allow protocol=TCP localport=8081-8092 profile=any remoteip=10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,127.0.0.1 | Out-Null
    if ($LASTEXITCODE -ne 0) {
        Add-Error 'failed to create Windows Firewall rule for ports 8081-8092' -Fatal
    }
}

function Set-LabClock {
    $beforeUtc = [DateTime]::UtcNow
    $targetUtc = $null
    if ($UtcNow -ne '') {
        try {
            $parsedUtc = [DateTime]::Parse(
                $UtcNow,
                [System.Globalization.CultureInfo]::InvariantCulture,
                [System.Globalization.DateTimeStyles]::RoundtripKind
            )
            $targetUtc = $parsedUtc.ToUniversalTime()
        } catch {
            Add-Error ('clock target parse: ' + $_.Exception.Message)
        }
    }

    try {
        Set-TimeZone -Id 'UTC' -ErrorAction Stop
    } catch {
        try {
            & tzutil.exe /s UTC | Out-Null
            if ($LASTEXITCODE -ne 0) {
                throw ('tzutil exited with ' + $LASTEXITCODE)
            }
        } catch {
            Add-Error ('timezone: ' + $_.Exception.Message)
        }
    }
    [System.TimeZoneInfo]::ClearCachedData()

    if ($null -ne $targetUtc) {
        try {
            $localTarget = [System.TimeZoneInfo]::ConvertTimeFromUtc($targetUtc, [System.TimeZoneInfo]::Local)
            Set-Date -Date $localTarget -ErrorAction Stop
        } catch {
            Add-Error ('clock sync: ' + $_.Exception.Message)
        }
    }

    $afterUtc = [DateTime]::UtcNow
    $offsetSeconds = $null
    if ($null -ne $targetUtc) {
        $offsetSeconds = [math]::Round(($afterUtc - $targetUtc).TotalSeconds, 3)
        if ([math]::Abs($offsetSeconds) -gt 5) {
            Add-Error ('clock offset after synchronization is ' + $offsetSeconds + ' seconds')
        }
    }

    return [pscustomobject]@{
        timezone = [System.TimeZoneInfo]::Local.Id
        utc_before = $beforeUtc.ToString('o')
        utc_after = $afterUtc.ToString('o')
        offset_seconds = $offsetSeconds
    }
}

function Initialize-Spooler {
    try {
        Set-Service -Name Spooler -StartupType Automatic -ErrorAction Stop
    } catch {
        Add-Error ('spooler startup type: ' + $_.Exception.Message)
    }
    try {
        $service = Get-Service -Name Spooler -ErrorAction Stop
        if ([string]$service.Status -ne 'Running') {
            Start-Service -Name Spooler -ErrorAction Stop
            $deadline = (Get-Date).AddSeconds(30)
            while ((Get-Date) -lt $deadline) {
                $service = Get-Service -Name Spooler -ErrorAction SilentlyContinue
                if ($null -ne $service -and [string]$service.Status -eq 'Running') {
                    break
                }
                Start-Sleep -Milliseconds 500
            }
        }
    } catch {
        Add-Error ('spooler start: ' + $_.Exception.Message)
    }
    $service = Get-Service -Name Spooler -ErrorAction SilentlyContinue
    if ($null -eq $service) {
        $status = 'Missing'
    } else {
        $status = [string]$service.Status
    }
    if ($status -ne 'Running') {
        Add-Error ('spooler status is ' + $status)
    }
    return $status
}

function Set-LabDefenderExclusion {
    try {
        Add-MpPreference -ExclusionPath $Root -ErrorAction Stop
        foreach ($process in @('w3wp.exe', 'dotnet.exe')) {
            Add-MpPreference -ExclusionProcess $process -ErrorAction Stop
        }
        return 'Excluded'
    } catch {
        return 'Unavailable'
    }
}

$principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'provision.ps1 requires an elevated Windows administrator token'
}

New-Item -ItemType Directory -Path $Root, $sitesDir, $hostDir, $logsDir -Force | Out-Null

$clock = Set-LabClock
$spoolerStatus = Initialize-Spooler
$defenderExclusion = Set-LabDefenderExclusion

Install-NetFx3IfRequested
try {
    Install-IisFeatures
} catch {
    Add-Error ('iis: ' + $_.Exception.Message) -Fatal
}

$hostingResult = Install-HostingBundleIfRequested
$hostingBundleExitCode = $hostingResult.ExitCode
$runtimes = @($hostingResult.Runtimes)
if (Test-Path $appcmd) {
    try {
        Restart-Service -Name W3SVC -Force -ErrorAction Stop
    } catch {
        Add-Error ('restart W3SVC after hosting bundle installation: ' + $_.Exception.Message)
    }
}

if (Test-Path $appcmd) {
    Ensure-FirewallRule
} else {
    Add-Error 'appcmd.exe is unavailable after IIS installation' -Fatal
}

$os = Get-CimInstance Win32_OperatingSystem
$netfx35 = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\NET Framework Setup\NDP\v3.5' -ErrorAction SilentlyContinue
$netfx4 = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\NET Framework Setup\NDP\v4\Full' -ErrorAction SilentlyContinue
$iisRegistry = Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\InetStp' -ErrorAction SilentlyContinue
$iisVersion = $null
if ($null -ne $iisRegistry) {
    if ($null -ne $iisRegistry.VersionString) {
        $iisVersion = [string]$iisRegistry.VersionString
    } elseif ($null -ne $iisRegistry.MajorVersion -and $null -ne $iisRegistry.MinorVersion) {
        $iisVersion = [string]$iisRegistry.MajorVersion + '.' + [string]$iisRegistry.MinorVersion
    }
}
$ancmV2 = Join-Path $env:ProgramFiles 'IIS\Asp.Net Core Module\V2\aspnetcorev2.dll'
$featureState = [ordered]@{}
foreach ($name in @(
    'Web-Server',
    'Web-Asp-Net',
    'Web-Asp-Net45',
    'Web-Net-Ext',
    'Web-Net-Ext45',
    'Web-ISAPI-Ext',
    'Web-ISAPI-Filter',
    'Web-ASP',
    'Web-WebSockets',
    'Web-Mgmt-Tools'
)) {
    $feature = Get-WindowsFeature -Name $name -ErrorAction SilentlyContinue
    if ($null -eq $feature) {
        $featureState[$name] = 'Unavailable'
    } elseif ($feature.Installed) {
        $featureState[$name] = 'Installed'
    } else {
        $featureState[$name] = 'Available'
    }
}

$odbcDriversX64 = @()
$odbcKeyX64 = Get-ItemProperty 'HKLM:\SOFTWARE\ODBC\ODBCINST.INI\ODBC Drivers' -ErrorAction SilentlyContinue
if ($null -ne $odbcKeyX64) {
    $odbcDriversX64 = @($odbcKeyX64.PSObject.Properties | Where-Object { $_.Name -notlike 'PS*' -and $_.Value -eq 'Installed' } | ForEach-Object { $_.Name })
}
$odbcDriversX86 = @()
$odbcKeyX86 = Get-ItemProperty 'HKLM:\SOFTWARE\WOW6432Node\ODBC\ODBCINST.INI\ODBC Drivers' -ErrorAction SilentlyContinue
if ($null -ne $odbcKeyX86) {
    $odbcDriversX86 = @($odbcKeyX86.PSObject.Properties | Where-Object { $_.Name -notlike 'PS*' -and $_.Value -eq 'Installed' } | ForEach-Object { $_.Name })
}
$interactiveSessions = @()
try {
    $interactiveSessions = @(Get-CimInstance Win32_Process -Filter "Name='explorer.exe'" -ErrorAction SilentlyContinue | ForEach-Object { [int]$_.SessionId } | Sort-Object -Unique)
} catch {
}

$result = [ordered]@{
    ok = ($fatalErrors.Count -eq 0)
    hostname = $env:COMPUTERNAME
    os_caption = [string]$os.Caption
    os_build = [int]$os.BuildNumber
    powershell_version = [string]$PSVersionTable.PSVersion
    iis_version = $iisVersion
    ancm_v2_installed = Test-Path $ancmV2
    netfx3_state = Get-NetFx3State
    netfx3_version = if ($null -ne $netfx35) { [string]$netfx35.Version } else { $null }
    netfx4_release = if ($null -ne $netfx4) { [int]$netfx4.Release } else { $null }
    netfx4_version = if ($null -ne $netfx4) { [string]$netfx4.Version } else { $null }
    iis_features = $featureState
    odbc_drivers_x64 = @($odbcDriversX64)
    odbc_drivers_x86 = @($odbcDriversX86)
    interactive_sessions = @($interactiveSessions)
    hosting_bundle_exit_code = $HostingBundleExitCode
    dotnet_runtimes = @($runtimes)
    firewall_rule = $firewallRule
    timezone = $clock.timezone
    clock_utc_before = $clock.utc_before
    clock_utc_after = $clock.utc_after
    clock_offset_seconds = $clock.offset_seconds
    spooler_status = $spoolerStatus
    defender_exclusion = $defenderExclusion
    pending_reboot = @($pendingReboot)
    warnings = @($warnings)
    fatal_errors = @($fatalErrors)
    root = $Root
}

Write-Output 'NOONE_LAB_RESULT_BEGIN'
$result | ConvertTo-Json -Depth 8
Write-Output 'NOONE_LAB_RESULT_END'
exit 0
