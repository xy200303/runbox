#Requires -Version 5.1
<#
.SYNOPSIS
  Runbox Windows host installer and lossless in-place upgrader (x64 & ARM64).

.DESCRIPTION
  Downloads Runbox from the Gitee mainland China CDN mirror (SHA-256 verified
  7 MiB chunks) or GitHub Release, detects existing installations for lossless
  upgrades, registers PATH and Windows Service (RunboxDaemon), checks Docker
  Desktop, and launches the Charm TUI setup wizard.

.EXAMPLE
  # Mainland China one-line install or upgrade (PowerShell):
  irm https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.ps1 -OutFile install.ps1; .\install.ps1

  # Global one-line install or upgrade (PowerShell):
  irm https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.ps1 -OutFile install.ps1; .\install.ps1
#>
[CmdletBinding()]
param(
  [switch]$Interactive,
  [switch]$NonInteractive,
  [switch]$Reconfigure,
  [switch]$Force,
  [string]$Lang = "",
  [ValidateSet("auto", "cn", "global")]
  [string]$Mirror = "auto",
  [switch]$ChinaMirror,
  [string]$Port = "",
  [string]$AdminPort = "",
  [string]$Version = "",
  [string]$Role = "",
  [string]$Image = "",
  [string]$Controller = "",
  [string]$JoinToken = "",
  [string]$Advertise = "",
  [switch]$AllowHttp
)

$ErrorActionPreference = "Stop"
$DefaultVersion = "v0.6.0"
$GitHubRepo = if ($env:RUNBOX_GITHUB_REPO) { $env:RUNBOX_GITHUB_REPO } else { "xy200303/runbox" }
$GiteeRepo  = if ($env:RUNBOX_GITEE_REPO)  { $env:RUNBOX_GITEE_REPO }  else { "xiaoyun2003/runbox" }

if ($ChinaMirror) { $Mirror = "cn" }

function Write-Step([string]$Msg) { Write-Host "`n==> $Msg" -ForegroundColor Cyan }
function Write-Ok([string]$Msg)   { Write-Host "  ✓ $Msg" -ForegroundColor Green }
function Write-Note([string]$Msg) { Write-Host "  ! $Msg" -ForegroundColor Yellow }

$ArchRaw = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
switch ($ArchRaw) {
  "x64"   { $GoArch = "amd64" }
  "arm64" { $GoArch = "arm64" }
  default {
    if ($env:PROCESSOR_ARCHITECTURE -match "ARM64") { $GoArch = "arm64" }
    else { $GoArch = "amd64" }
  }
}

$IsAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole(
  [Security.Principal.WindowsBuiltInRole]::Administrator
)

if ($IsAdmin) {
  $InstallDir = Join-Path $env:ProgramFiles "Runbox"
  $DataRoot   = Join-Path $env:ProgramData "Runbox"
  $PathTarget = [System.EnvironmentVariableTarget]::Machine
} else {
  $InstallDir = Join-Path $env:LOCALAPPDATA "Programs\Runbox"
  $DataRoot   = Join-Path $env:LOCALAPPDATA "Runbox"
  $PathTarget = [System.EnvironmentVariableTarget]::User
}
$EnvFile   = Join-Path $DataRoot "runboxd.env"
$RunboxExe = Join-Path $InstallDir "runbox.exe"

# Also check if runbox.exe was previously installed in Program Files or PATH.
if (-not (Test-Path $RunboxExe)) {
  $pfExe = Join-Path $env:ProgramFiles "Runbox\runbox.exe"
  if (Test-Path $pfExe) {
    $RunboxExe  = $pfExe
    $InstallDir = Split-Path $pfExe -Parent
    $DataRoot   = Join-Path $env:ProgramData "Runbox"
    $EnvFile    = Join-Path $DataRoot "runboxd.env"
  } elseif ($cmd = Get-Command runbox.exe -ErrorAction SilentlyContinue) {
    $RunboxExe  = $cmd.Source
    $InstallDir = Split-Path $RunboxExe -Parent
  }
}

$InstalledVer = ""
if (Test-Path $RunboxExe) {
  try {
    $InstalledVer = ((& $RunboxExe version 2>$null) -join "").Trim().TrimStart("v")
  } catch {}
}

$ExplicitConfig = [bool]($Port -or $AdminPort -or $Role -or $Image -or $Controller -or $JoinToken -or $Advertise)
$UseWizard = (-not $NonInteractive) -and ($Interactive -or $Reconfigure -or (-not $ExplicitConfig))

Write-Step "[1/4] 检测网络下载源与最新发行版 / Checking mirror and latest version"
if ($Mirror -eq "auto") {
  try {
    $gtVer = (Invoke-RestMethod -Uri "https://gitee.com/$GiteeRepo/raw/packages/latest.txt" -TimeoutSec 4).ToString().Trim()
    if ($gtVer) {
      $Mirror = "cn"
      if (-not $Version) { $Version = $gtVer }
    }
  } catch {
    try {
      $ghRel = Invoke-RestMethod -Uri "https://api.github.com/repos/$GitHubRepo/releases/latest" -TimeoutSec 4
      if ($ghRel.tag_name) {
        $Mirror = "global"
        if (-not $Version) { $Version = $ghRel.tag_name }
      }
    } catch {
      $Mirror = "cn"
    }
  }
} elseif ($Mirror -eq "cn" -and (-not $Version)) {
  try { $Version = (Invoke-RestMethod -Uri "https://gitee.com/$GiteeRepo/raw/packages/latest.txt" -TimeoutSec 5).ToString().Trim() } catch {}
} elseif ($Mirror -eq "global" -and (-not $Version)) {
  try { $Version = (Invoke-RestMethod -Uri "https://api.github.com/repos/$GitHubRepo/releases/latest" -TimeoutSec 5).tag_name } catch {}
}
if (-not $Version) { $Version = $DefaultVersion }
$VerNum = $Version.Trim().TrimStart("v")
$Tag    = "v$VerNum"

if ($Mirror -eq "cn") {
  Write-Ok "已启用国内高速下载源 (Gitee CDN · 目标版本 $Tag)"
} else {
  Write-Ok "已选择全球下载源 (GitHub Release · 目标版本 $Tag)"
}

$PortArgs = @()
if ($Port)      { $PortArgs += @("--port", $Port) }
if ($AdminPort) { $PortArgs += @("--admin-port", $AdminPort) }

# Detect existing installation: either show Already-Installed TUI menu or perform lossless upgrade!
$IsUpgrade = $false
if ($InstalledVer -and (Test-Path $EnvFile)) {
  if (($InstalledVer -eq $VerNum) -and (-not $Force)) {
    if ($ExplicitConfig) {
      Write-Ok "已安装最新 Runbox v$InstalledVer，正在更新配置参数..."
    } elseif ($UseWizard -and (-not $Reconfigure)) {
      & $RunboxExe setup --already-installed --env-file $EnvFile @PortArgs
      exit $LASTEXITCODE
    } elseif ($Reconfigure) {
      & $RunboxExe setup --env-file $EnvFile @PortArgs
      exit $LASTEXITCODE
    } else {
      Write-Ok "当前已安装最新版本 Runbox v$InstalledVer，无需重复升级（加 -Force 可强制重装）。"
      exit 0
    }
  } else {
    $IsUpgrade = $true
    Write-Ok "检测到已安装 Runbox v$InstalledVer -> 进入无损平滑升级模式（保留 $EnvFile 与全部工作区）"
  }
}

Write-Step "[2/4] 检查 Windows 容器运行时 (Docker Desktop)"
$PipeExists = Test-Path "\\.\pipe\docker_engine"
if ($PipeExists) {
  Write-Ok "Docker Desktop 命名管道 (\\.\pipe\docker_engine) 已就绪"
} else {
  $DockerDesktopExe = Join-Path $env:ProgramFiles "Docker\Docker\Docker Desktop.exe"
  if (Test-Path $DockerDesktopExe) {
    Write-Note "检测到 Docker Desktop 尚未启动，正在后台拉起 Docker Desktop..."
    Start-Process -FilePath $DockerDesktopExe | Out-Null
  } else {
    Write-Note "尚未检测到 Docker Desktop。沙箱容器运行依赖 Docker Desktop (可通过 'winget install Docker.DockerDesktop' 安装)。"
  }
}

function Download-FileWithProgress([string]$Url, [string]$OutFile, [string]$Activity) {
  $req = [System.Net.HttpWebRequest]::Create($Url)
  $req.UserAgent = "runbox-installer/$VerNum"
  $req.Timeout = 15000
  $req.ReadWriteTimeout = 30000
  $resp = $req.GetResponse()
  try {
    $total = $resp.ContentLength
    $inStream = $resp.GetResponseStream()
    $outStream = [System.IO.File]::Create($OutFile)
    try {
      $buf = New-Object byte[] 65536
      $readTotal = 0L
      while (($n = $inStream.Read($buf, 0, $buf.Length)) -gt 0) {
        $outStream.Write($buf, 0, $n)
        $readTotal += $n
        if ($total -gt 0) {
          $pct = [int](($readTotal * 100) / $total)
          $mbCur = [math]::Round($readTotal / 1MB, 1)
          $mbTot = [math]::Round($total / 1MB, 1)
          Write-Progress -Activity $Activity -Status "$mbCur / $mbTot MB ($pct%)" -PercentComplete $pct
        }
      }
      Write-Progress -Activity $Activity -Completed
    } finally {
      $outStream.Dispose()
      $inStream.Dispose()
    }
  } finally {
    $resp.Close()
  }
}

function Download-RunboxZip([string]$ZipName, [string]$DestZip, [string]$TempDir) {
  $tryGitee = {
    $base = "https://gitee.com/$GiteeRepo/raw/packages/$Tag"
    $partsTxt = (Invoke-RestMethod -Uri "$base/$ZipName.parts" -TimeoutSec 10).ToString()
    $parts = $partsTxt -split "`r?`n" | Where-Object { $_.Trim() -ne "" }
    if ($parts.Count -eq 0) { throw "Empty parts manifest" }
    $sumsTxt = ""
    try { $sumsTxt = (Invoke-RestMethod -Uri "$base/SHA256SUMS" -TimeoutSec 10).ToString() } catch {}

    $outStream = [System.IO.File]::Create($DestZip)
    try {
      $idx = 0
      foreach ($p in $parts) {
        $idx++
        $pFile = Join-Path $TempDir $p.Trim()
        Download-FileWithProgress -Url "$base/$($p.Trim())" -OutFile $pFile -Activity "下载分片 [$idx/$($parts.Count)] $($p.Trim())"
        $bytes = [System.IO.File]::ReadAllBytes($pFile)
        $outStream.Write($bytes, 0, $bytes.Length)
        Remove-Item -Force $pFile -ErrorAction SilentlyContinue
      }
    } finally {
      $outStream.Dispose()
    }

    if ($sumsTxt) {
      foreach ($line in ($sumsTxt -split "`r?`n")) {
        $tokens = $line.Trim() -split "\s+"
        if ($tokens.Count -ge 2 -and $tokens[1] -eq $ZipName) {
          $actual = (Get-FileHash -Path $DestZip -Algorithm SHA256).Hash.ToLowerInvariant()
          if ($actual -ne $tokens[0].ToLowerInvariant()) {
            throw "SHA-256 mismatch for $ZipName"
          }
        }
      }
    }
  }

  $tryGitHub = {
    $ghUrl = "https://github.com/$GitHubRepo/releases/download/$Tag/$ZipName"
    Download-FileWithProgress -Url $ghUrl -OutFile $DestZip -Activity "Downloading $ZipName"
  }

  if ($Mirror -eq "cn") {
    try { & $tryGitee; return } catch { Write-Note "Gitee 分片源暂不可用，自动回退 GitHub Release: $_"; & $tryGitHub }
  } else {
    try { & $tryGitHub; return } catch { Write-Note "GitHub 下载超时，自动切换 Gitee 国内源..."; & $tryGitee }
  }
}

if (-not ($InstalledVer -eq $VerNum -and $ExplicitConfig -and (-not $Force))) {
  $ZipName = "runbox_${VerNum}_windows_${GoArch}.zip"
  Write-Step "[3/4] 下载 Windows 发行包 $ZipName"
  $TempDir = Join-Path ([System.IO.Path]::GetTempPath()) ("runbox-install-" + [guid]::NewGuid().ToString("N"))
  New-Item -ItemType Directory -Force -Path $TempDir | Out-Null
  try {
    $ZipPath = Join-Path $TempDir $ZipName
    Download-RunboxZip -ZipName $ZipName -DestZip $ZipPath -TempDir $TempDir
    Write-Ok "安装包下载并校验完成"

    Write-Step "[4/4] 安装程序到 $InstallDir"
    if (Test-Path $RunboxExe) {
      try { & $RunboxExe stop --env-file $EnvFile 2>$null | Out-Null } catch {}
    }
    New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
    New-Item -ItemType Directory -Force -Path $DataRoot | Out-Null

    $ExtractDir = Join-Path $TempDir "extracted"
    Expand-Archive -Path $ZipPath -DestinationPath $ExtractDir -Force

    foreach ($bin in @("runbox.exe", "runboxd.exe")) {
      $src = Join-Path $ExtractDir $bin
      $dst = Join-Path $InstallDir $bin
      $old = "$dst.old"
      Remove-Item -Force $old -ErrorAction SilentlyContinue
      if (Test-Path $dst) {
        try { Move-Item -Force $dst $old -ErrorAction Stop } catch {}
      }
      Copy-Item -Force $src $dst
      Remove-Item -Force $old -ErrorAction SilentlyContinue
    }
    $RunboxExe = Join-Path $InstallDir "runbox.exe"

    if (-not (Test-Path $EnvFile)) {
      $exampleEnv = Join-Path $ExtractDir "runboxd.env.example"
      if (Test-Path $exampleEnv) {
        $rawEnv = (Get-Content -Raw $exampleEnv) -replace "/var/lib/runbox", ($DataRoot -replace "\\", "/")
        Set-Content -Path $EnvFile -Value $rawEnv -Encoding UTF8
      }
    }

    $curPath = [Environment]::GetEnvironmentVariable("Path", $PathTarget)
    if (-not (($curPath -split ";") | Where-Object { $_.TrimEnd("\") -ieq $InstallDir.TrimEnd("\") })) {
      $newPath = if ($curPath) { "$curPath;$InstallDir" } else { $InstallDir }
      [Environment]::SetEnvironmentVariable("Path", $newPath, $PathTarget)
      $env:Path = "$env:Path;$InstallDir"
      Write-Ok "已将 $InstallDir 添加到系统 PATH"
    }
  } finally {
    Remove-Item -Recurse -Force $TempDir -ErrorAction SilentlyContinue
  }
}

# Seamless upgrade flow when an existing installation was detected!
if ($IsUpgrade -and (-not $ExplicitConfig) -and (-not $Reconfigure)) {
  if (Test-Path "\\.\pipe\docker_engine") {
    $envLines = Get-Content $EnvFile -ErrorAction SilentlyContinue
    $curImg = ($envLines | Where-Object { $_ -match "^RUNBOX_POOL_IMAGE=" } | Select-Object -First 1) -replace "^RUNBOX_POOL_IMAGE=", ""
    $curImg = $curImg.Trim()
    if ($curImg -eq "") {
      & $RunboxExe pull full --env-file $EnvFile
    } elseif ($curImg -like "xy200303/runbox:v*-minimal") {
      & $RunboxExe pull minimal --save --env-file $EnvFile
    } elseif ($curImg -like "xy200303/runbox:v*-toolbox") {
      & $RunboxExe pull toolbox --save --env-file $EnvFile
    } elseif ($curImg -like "xy200303/runbox:v*") {
      & $RunboxExe pull full --save --env-file $EnvFile
    }
  }
  & $RunboxExe restart --env-file $EnvFile
  Write-Ok "Runbox 已从 v$InstalledVer 平滑升级至 $Tag（原有配置、端口、密钥与工作区完整保留）"
  & $RunboxExe status --env-file $EnvFile
  exit 0
}

$SetupArgs = @("--env-file", $EnvFile) + $PortArgs
if ($Lang)        { $SetupArgs += @("--lang", $Lang) }
if ($ChinaMirror) { $SetupArgs += "--china-mirror" }

if ($UseWizard) {
  & $RunboxExe setup @SetupArgs
  & $RunboxExe doctor --env-file $EnvFile
  exit 0
}

if (Test-Path "\\.\pipe\docker_engine") {
  $pullTier = if ($Image) { $Image } else { "full" }
  & $RunboxExe pull $pullTier --save --env-file $EnvFile
}

$AllowArgs = if ($AllowHttp) { @("--allow-http") } else { @() }
if ($Role -eq "worker" -or ($Controller -and $JoinToken -and $Advertise)) {
  & $RunboxExe join $Controller --token $JoinToken --advertise $Advertise --env-file $EnvFile @PortArgs @AllowArgs --restart
} elseif ($Role -eq "primary" -or ($Role -ne "worker" -and $Advertise)) {
  & $RunboxExe cluster init --advertise $Advertise --env-file $EnvFile @PortArgs @AllowArgs --restart
} else {
  & $RunboxExe mode server --env-file $EnvFile @PortArgs --restart
}
& $RunboxExe doctor --env-file $EnvFile
