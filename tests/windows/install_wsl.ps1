#Requires -Version 5.1
# Unit tests use the installer's actual functions and fake platform operations.
$ErrorActionPreference = "Stop"
$installer = (Resolve-Path (Join-Path $PSScriptRoot "..\..\deploy\install.ps1")).Path
$src = [IO.File]::ReadAllText($installer)
if ($src -match '[^\x00-\x7f]') { throw "Installer must remain ASCII." }
$errors = $null
$ast = [Management.Automation.Language.Parser]::ParseInput($src, [ref]$null, [ref]$errors)
if ($errors) { throw $errors[0] }
if (-not ($ast.ParamBlock.Parameters.Name.VariablePath.UserPath -contains 'WSL2')) {
    throw 'Missing WSL2 installer option'
}
# Both entry points must take the opt-in branch before attempting native UAC
# or Docker Desktop discovery. Invalid arguments are rejected before any writes.
$hostExe = (Get-Process -Id $PID).Path
$fileOutput = & $hostExe -NoProfile -NonInteractive -File $installer -WSL2 -Port 0
if ($LASTEXITCODE -ne 1 -or ($fileOutput -join '') -notmatch '65535') {
    throw 'File entry point did not reject the invalid WSL port'
}
$path = $installer.Replace("'", "''")
$inline = "& ([ScriptBlock]::Create([IO.File]::ReadAllText('$path'))) -WSL2 -Image invalid#name"
$inlineOutput = & $hostExe -NoProfile -NonInteractive -Command $inline
if (($inlineOutput -join '') -notmatch 'Invalid image name') {
    throw 'Inline installer did not validate the image name'
}
$functions = $ast.FindAll({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst]}, $false)
foreach ($def in $functions) {
    . ([scriptblock]::Create($def.Extent.Text))
}

function Assert-Fails([scriptblock]$Test, [string]$Pattern) {
    try { & $Test } catch {
        if ($_.Exception.Message -match $Pattern) { return }
        throw
    }
    throw "Expected failure matching $Pattern"
}

& {
    $WslName = 'Runbox'
    $WslRoot = 'C:\Users\Local User\Runbox\WSL'
    function Test-Path { $true }
    function Get-ChildItem { @{PSPath = 'fixture'} }
    function Get-ItemProperty { $fixture }
    $fixture = @{DistributionName = 'Ubuntu'; BasePath = $WslRoot; Version = 2}
    if (Get-RunboxDistro) { throw "Claimed a different distro" }
    $fixture.DistributionName = 'Runbox'
    $fixture.Version = 1
    Assert-Fails { Get-RunboxDistro } 'different distribution'
    $fixture.Version = 2
    $fixture.BasePath = 'C:\Elsewhere'
    Assert-Fails { Get-RunboxDistro } 'different distribution'
    $fixture.BasePath = '\\?\' + $WslRoot + '\'
    if (-not (Get-RunboxDistro)) { throw "Extended path not recognized" }
}

& {
    $DefaultVersion = 'v1.2.3'
    $Mirror = 'cn'
    $GitHubRepo = 'owner/project'
    $GiteeRepo = 'owner/project'
    $laRoot = 'C:\User data'
    $script:events = @()
    $script:fixtureDistro = $null
    function Format-Msg { 'test' }
    function Write-Step {}
    function Write-Ok {}
    function Write-Host {}
    function Get-RunboxDistro { $script:fixtureDistro }
    function Test-RunboxPort($Number) { $script:events += "port-$Number" }
    function Initialize-WslPlatform { $script:events += 'platform' }
    function Import-RunboxUbuntu { $script:events += "import-$WslName" }
    function Initialize-RunboxLinux { $script:events += 'engine' }
    function Install-RunboxLinux { $script:events += "$ListenPort-$Tier-$VerNum" }
    function Wait-RunboxLocalhost($Url) {
        $script:events += $Url
        if ($unhealthy) { throw 'unhealthy' }
    }
    function Start-RunboxWslSession { $script:events += 'autostart' }
    function Test-Path { $true }
    function Get-Content { $fixtureID }
    function Invoke-RunboxLinux { '48172' }

    Assert-Fails { $Port = "65536"; Install-RunboxWsl } '65535'
    Assert-Fails { $Image = 'a; date'; Install-RunboxWsl } 'image'
    Assert-Fails { $Version = '../v1'; Install-RunboxWsl } 'version'
    Assert-Fails { $JoinToken = 'private'; Install-RunboxWsl } 'standalone'
    if ($script:events) { throw 'Invalid request had side effects' }

    Install-RunboxWsl
    if (($script:events -join ',') -ne 'port-38099,platform,import-Runbox,engine,38099-auto-1.2.3,http://127.0.0.1:38099,autostart') {
        throw "Unexpected fresh install sequence: $script:events"
    }
    $script:events = @()
    $script:fixtureDistro = @{PSChildName = 'owned'}
    $fixtureID = 'other'
    Assert-Fails { Install-RunboxWsl } 'not managed'
    if ($script:events) { throw 'Modified an unowned installation' }
    $fixtureID = 'owned'
    Install-RunboxWsl
    if (($script:events -join ',') -ne 'platform,engine,48172-auto-1.2.3,http://127.0.0.1:48172,autostart') {
        throw "Existing state was not preserved: $script:events"
    }
    $script:events = @()
    Assert-Fails { $unhealthy = $true; $Image = 'minimal'; $Port = '43000'; Install-RunboxWsl } 'unhealthy'
    if (($script:events -join ',') -ne 'platform,port-43000,engine,43000-minimal-1.2.3,http://127.0.0.1:43000') {
        throw "Unhealthy install registered autostart or lost settings: $script:events"
    }
}

& {
    $WslName = 'Runbox'
    $WslExe = 'C:\Windows\System32\wsl.exe'
    function Test-Path { $true }
    function Start-Process([string]$FilePath, [string]$ArgumentList, [string]$WindowStyle, [switch]$PassThru) {
        if ($FilePath -ne $WslExe -or $WindowStyle -ne 'Hidden' -or $ArgumentList -notlike '-d Runbox *') {
            throw 'Unexpected background process'
        }
        $mock = [PSCustomObject]@{ExitCode = $result}
        Add-Member -InputObject $mock -MemberType ScriptMethod -Name WaitForExit -Value { $true }
        return $mock
    }
    function New-ItemProperty([string]$LiteralPath,[string]$Name,[string]$Value) {
        if ($LiteralPath -notlike 'HKCU:*' -or $Name -ne 'RunboxWSL' -or $Value.Length -gt 260 -or
            $Value -notlike '*-d Runbox *flock *sleep infinity*') { throw "Invalid startup entry" }
        $script:registered = $true
    }
    $result = 1
    Assert-Fails { Start-RunboxWslSession } 'keep the Runbox'
    if ($script:registered) { throw 'Registered a broken session' }
    $result = 42 # lock held by an existing foreground command
    Start-RunboxWslSession
    if (-not $script:registered) { throw 'Missing login startup entry' }
}

$listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
try {
    $listener.Start()
    Assert-Fails { Test-RunboxPort $listener.LocalEndpoint.Port } 'another port'
} finally { $listener.Stop() }
Write-Host 'Windows WSL installer checks passed.'
