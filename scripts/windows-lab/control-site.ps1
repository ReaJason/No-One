param(
    [string]$Name = '',
    [Parameter(Mandatory = $true)]
    [ValidateSet('status', 'recycle', 'start', 'stop', 'deploy-ashx', 'deploy-middleware', 'stop-spooler', 'start-spooler', 'spooler-status', 'appx-status', 'stop-appx', 'start-appx', 'crash-events')]
    [string]$Action,
    [string]$Root = 'C:\noone-lab',
    [string]$Source = '',
    [string]$Since = ''
)

$ErrorActionPreference = 'Stop'
$OutputEncoding = New-Object System.Text.UTF8Encoding($false)
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)

$appcmd = Join-Path $env:WINDIR 'System32\inetsrv\appcmd.exe'
$poolName = ''
$siteName = ''
$sitePath = ''
if ($Name -ne '') {
    if ($Name -notmatch '^[A-Za-z0-9._-]+$') {
        throw 'site name contains unsupported characters'
    }
    $poolName = 'NoOneLab-' + $Name
    $siteName = 'NoOneLab-' + $Name
    $sitePath = [IO.Path]::GetFullPath((Join-Path $Root ('sites\' + $Name))).TrimEnd('\')
}

function Get-ServiceState {
    param([string]$ServiceName)
    $service = Get-Service -Name $ServiceName -ErrorAction Stop
    return [string]$service.Status
}

function Get-OptionalServiceState {
    param([string]$ServiceName)
    $service = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
    if ($null -eq $service) {
        return 'NotFound'
    }
    return [string]$service.Status
}

function Start-LabService {
    param([string]$ServiceName)
    $state = Get-OptionalServiceState $ServiceName
    if ($state -eq 'NotFound') {
        throw ($ServiceName + ' is not installed')
    }
    if ($state -ne 'Running') {
        Start-Service -Name $ServiceName -ErrorAction Stop
    }
    $deadline = (Get-Date).AddSeconds(30)
    while ((Get-OptionalServiceState $ServiceName) -ne 'Running' -and (Get-Date) -lt $deadline) {
        Start-Sleep -Milliseconds 300
    }
    if ((Get-OptionalServiceState $ServiceName) -ne 'Running') {
        throw ($ServiceName + ' did not start')
    }
}

function Stop-LabService {
    param([string]$ServiceName)
    $state = Get-OptionalServiceState $ServiceName
    if ($state -eq 'NotFound') {
        throw ($ServiceName + ' is not installed')
    }
    if ($state -ne 'Stopped') {
        Stop-Service -Name $ServiceName -ErrorAction Stop
    }
    $deadline = (Get-Date).AddSeconds(30)
    while ((Get-OptionalServiceState $ServiceName) -ne 'Stopped' -and (Get-Date) -lt $deadline) {
        Start-Sleep -Milliseconds 300
    }
    if ((Get-OptionalServiceState $ServiceName) -ne 'Stopped') {
        throw ($ServiceName + ' did not stop')
    }
}

function Copy-IntoStoppedPool {
    param(
        [string]$SourceFile,
        [string]$DestinationFile
    )
    $deadline = (Get-Date).AddSeconds(30)
    while ($true) {
        try {
            Copy-Item -Path $SourceFile -Destination $DestinationFile -Force -ErrorAction Stop
            return
        } catch {
            if ((Get-Date) -ge $deadline) {
                throw ('failed to replace ' + $DestinationFile + ': ' + $_.Exception.Message)
            }
            Start-Sleep -Milliseconds 500
        }
    }
}

switch ($Action) {
    'recycle' {
        if ($poolName -eq '') { throw 'site name is required for recycle' }
        & $appcmd start apppool "/apppool.name:$poolName" 2>$null | Out-Null
        & $appcmd recycle apppool "/apppool.name:$poolName" | Out-Null
        if ($LASTEXITCODE -ne 0) { throw ('failed to recycle app pool ' + $poolName) }
    }
    'start' {
        if ($poolName -eq '') { throw 'site name is required for start' }
        & $appcmd start apppool "/apppool.name:$poolName" | Out-Null
        & $appcmd start site "/site.name:$siteName" | Out-Null
    }
    'stop' {
        if ($poolName -eq '') { throw 'site name is required for stop' }
        & $appcmd stop site "/site.name:$siteName" | Out-Null
        & $appcmd stop apppool "/apppool.name:$poolName" | Out-Null
    }
    'deploy-ashx' {
        if ($sitePath -eq '' -or $Source -eq '') { throw 'site name and source are required' }
        if (-not (Test-Path $Source)) { throw ('source file does not exist: ' + $Source) }
        & $appcmd stop apppool "/apppool.name:$poolName" 2>$null | Out-Null
        Copy-IntoStoppedPool -SourceFile $Source -DestinationFile (Join-Path $sitePath 'noone.ashx')
        & $appcmd start apppool "/apppool.name:$poolName" | Out-Null
        if ($LASTEXITCODE -ne 0) { throw ('failed to recycle app pool ' + $poolName) }
        & $appcmd start site "/site.name:$siteName" 2>$null | Out-Null
    }
    'deploy-middleware' {
        if ($sitePath -eq '' -or $Source -eq '') { throw 'site name and source are required' }
        if (-not (Test-Path $Source)) { throw ('source file does not exist: ' + $Source) }
        & $appcmd stop apppool "/apppool.name:$poolName" 2>$null | Out-Null
        Copy-IntoStoppedPool -SourceFile $Source -DestinationFile (Join-Path $sitePath 'NoOneMiddleware.dll')
        & $appcmd start apppool "/apppool.name:$poolName" | Out-Null
        if ($LASTEXITCODE -ne 0) { throw ('failed to recycle app pool ' + $poolName) }
        & $appcmd start site "/site.name:$siteName" 2>$null | Out-Null
    }
    'stop-spooler' {
        Stop-LabService 'Spooler'
    }
    'start-spooler' {
        Start-LabService 'Spooler'
    }
    'stop-appx' {
        Stop-LabService 'AppXSvc'
    }
    'start-appx' {
        Start-LabService 'AppXSvc'
    }
    'crash-events' {
        $applicationLog = 'App' + 'lication'
        $systemLog = 'Sys' + 'tem'
        $applicationFilter = @{
            LogName = $applicationLog
            Id = 1000
        }
        $systemFilter = @{
            LogName = $systemLog
            Id = @(5009, 5011)
        }
        $endTime = Get-Date
        $applicationFilter['EndTime'] = $endTime
        $systemFilter['EndTime'] = $endTime
        if ($Since -ne '') {
            $startTime = [DateTimeOffset]::Parse($Since).LocalDateTime
            $applicationFilter['StartTime'] = $startTime
            $systemFilter['StartTime'] = $startTime
        }
        $applicationEvents = @(Get-WinEvent -FilterHashtable $applicationFilter -ErrorAction SilentlyContinue | Where-Object {
            $_.Message -match '(?i)(w3wp|dotnet)\.exe'
        })
        $systemEvents = @(Get-WinEvent -FilterHashtable $systemFilter -ErrorAction SilentlyContinue | Where-Object {
            $_.ProviderName -eq 'WAS' -or $_.ProviderName -like 'Microsoft-Windows-WAS*'
        })
        $crashEvents = @(@($applicationEvents) + @($systemEvents) | Sort-Object TimeCreated, RecordId | ForEach-Object {
            [ordered]@{
                record_id = $_.RecordId
                time_created = $_.TimeCreated.ToUniversalTime().ToString('o')
                provider = $_.ProviderName
                event_id = $_.Id
                message = $_.Message
            }
        })
    }
}

$result = [ordered]@{
    ok = $true
    action = $Action
    site = $siteName
    app_pool = $poolName
    spooler = Get-ServiceState 'Spooler'
}
if ($Action -eq 'appx-status' -or $Action -eq 'stop-appx' -or $Action -eq 'start-appx') {
    $result['appx_service'] = Get-OptionalServiceState 'AppXSvc'
}
if ($Action -eq 'crash-events') {
    $result['since'] = $Since
    $result['crash_events'] = @($crashEvents)
}
Write-Output 'NOONE_LAB_RESULT_BEGIN'
$result | ConvertTo-Json -Depth 6
Write-Output 'NOONE_LAB_RESULT_END'
