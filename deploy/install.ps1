#Requires -Version 5.1
<#
.SYNOPSIS
  Runbox Windows host installer and lossless in-place upgrader (x64 & ARM64).

.DESCRIPTION
  Downloads Runbox directly from the Gitee Release mainland China CDN or GitHub
  Release (SHA-256 verified full archive), detects existing installations for
  lossless upgrades, registers PATH and Windows Service (RunboxDaemon), checks
  Docker Desktop, and launches the Charm TUI setup wizard.

.EXAMPLE
  # Mainland China one-line install or upgrade (PowerShell):
  irm https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.ps1 -OutFile install.ps1; .\install.ps1

  # Global one-line install or upgrade (PowerShell):
  irm https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.ps1 -OutFile install.ps1; .\install.ps1
#>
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
$DefaultVersion = "v0.6.5"

# Pure-ASCII Unicode message table so BOM-less `irm -OutFile` and `iex (irm ...)`
# render identically without mojibake on CP936 (GBK) and CP65001 (UTF-8) consoles.
$Script:Messages = @{
  okMark    = "\u2713"
  errMark   = "\u2717"
  step1     = "[1/4] \u68c0\u6d4b\u7f51\u7edc\u4e0b\u8f7d\u6e90\u4e0e\u6700\u65b0\u53d1\u884c\u7248 / Checking mirror and latest version"
  mirrorCn  = "\u5df2\u542f\u7528\u56fd\u5185\u9ad8\u901f\u4e0b\u8f7d\u6e90 (Gitee CDN \u00b7 \u76ee\u6807\u7248\u672c {0})"
  mirrorGlb = "\u5df2\u9009\u62e9\u5168\u7403\u4e0b\u8f7d\u6e90 (GitHub Release \u00b7 \u76ee\u6807\u7248\u672c {0})"
  updCfg    = "\u5df2\u5b89\u88c5\u6700\u65b0 Runbox v{0}\uff0c\u6b63\u5728\u66f4\u65b0\u914d\u7f6e\u53c2\u6570..."
  upToDate  = "\u5f53\u524d\u5df2\u5b89\u88c5\u6700\u65b0\u7248\u672c Runbox v{0}\uff0c\u65e0\u9700\u91cd\u590d\u5347\u7ea7\uff08\u52a0 -Force \u53ef\u5f3a\u5236\u91cd\u88c5\uff09\u3002"
  upgMode   = "\u68c0\u6d4b\u5230\u5df2\u5b89\u88c5 Runbox v{0} -> \u8fdb\u5165\u65e0\u635f\u5e73\u6ed1\u5347\u7ea7\u6a21\u5f0f\uff08\u4fdd\u7559 {1} \u4e0e\u5168\u90e8\u5de5\u4f5c\u533a\uff09"
  step2     = "[2/4] \u68c0\u67e5 Windows \u5bb9\u5668\u8fd0\u884c\u65f6 (Docker Desktop)"
  pipeOk    = "Docker Desktop \u547d\u540d\u7ba1\u9053 (\\\\.\\pipe\\docker_engine) \u5df2\u5c31\u7eea"
  startDd   = "\u68c0\u6d4b\u5230 Docker Desktop \u5c1a\u672a\u542f\u52a8\uff0c\u6b63\u5728\u540e\u53f0\u62c9\u8d77 Docker Desktop..."
  noDd      = "\u5c1a\u672a\u68c0\u6d4b\u5230 Docker Desktop\u3002\u6c99\u7bb1\u5bb9\u5668\u8fd0\u884c\u4f9d\u8d56 Docker Desktop (\u53ef\u901a\u8fc7 'winget install Docker.DockerDesktop' \u5b89\u88c5)\u3002"
  dlAct     = "\u4e0b\u8f7d\u53d1\u884c\u5305 {0}"
  fbGh      = "Gitee Release \u6682\u4e0d\u53ef\u7528\uff0c\u81ea\u52a8\u56de\u9000 GitHub Release: {0}"
  fbGt      = "GitHub \u4e0b\u8f7d\u8d85\u65f6\uff0c\u81ea\u52a8\u5207\u6362 Gitee Release \u56fd\u5185\u6e90..."
  step3     = "[3/4] \u4e0b\u8f7d Windows \u53d1\u884c\u5305 {0}"
  dlOk      = "\u5b89\u88c5\u5305\u4e0b\u8f7d\u5e76\u6821\u9a8c\u5b8c\u6210"
  step4     = "[4/4] \u5b89\u88c5\u7a0b\u5e8f\u5230 {0}"
  pathOk    = "\u5df2\u5c06 {0} \u6dfb\u52a0\u5230 PATH"
  upgDone   = "Runbox \u5df2\u4ece v{0} \u5e73\u6ed1\u5347\u7ea7\u81f3 {1}\uff08\u539f\u6709\u914d\u7f6e\u3001\u7aef\u53e3\u3001\u5bc6\u94a5\u4e0e\u5de5\u4f5c\u533a\u5b8c\u6574\u4fdd\u7559\uff09"
  needAdmin = "\u68c0\u6d4b\u5230\u7cfb\u7edf\u76ee\u5f55\u5b89\u88c5 ({0})\uff0c\u8bf7\u4f7f\u7528\u7ba1\u7406\u5458\u6743\u9650 PowerShell \u6267\u884c\u5347\u7ea7\u3002"
  errPrefix = "\u5b89\u88c5\u811a\u672c\u6267\u884c\u51fa\u9519: {0}"
}

function Format-Msg([string]$Key, [object[]]$FmtArgs = @()) {
  $raw = $Script:Messages[$Key]
  if (-not $raw) { return $Key }
  $tpl = [regex]::Unescape($raw)
  if ($null -ne $FmtArgs -and $FmtArgs.Count -gt 0) {
    return ($tpl -f $FmtArgs)
  }
  return $tpl
}

function Safe-Trim([object]$Val) {
  if ($null -eq $Val) { return "" }
  return (([string]$Val) -replace "^\s+|\s+$", "")
}

function Safe-TrimSlash([object]$Val) {
  $s = Safe-Trim $Val
  return ($s -replace "[\\/]+$", "")
}

function Safe-Lower([object]$Val) {
  $s = Safe-Trim $Val
  if ([string]::IsNullOrEmpty($s)) { return "" }
  return [System.Globalization.CultureInfo]::InvariantCulture.TextInfo.ToLower($s)
}

function Normalize-Ver([object]$Val) {
  $s = Safe-Trim $Val
  return ($s -replace "^[vV]+", "")
}

$Script:OkGlyph  = Format-Msg "okMark"
$Script:ErrGlyph = Format-Msg "errMark"

function Write-Step([string]$Msg) { Write-Host "`n==> $Msg" -ForegroundColor Cyan }
function Write-Ok([string]$Msg)   { Write-Host "  $($Script:OkGlyph) $Msg" -ForegroundColor Green }
function Write-Note([string]$Msg) { Write-Host "  ! $Msg" -ForegroundColor Yellow }

function Download-FileWithProgress([string]$Url, [string]$OutFile, [string]$Activity, [string]$VerLabel) {
  $req = $null
  $resp = $null
  $inStream = $null
  $outStream = $null
  try {
    $req = [System.Net.HttpWebRequest]::Create($Url)
    if ($null -eq $req) {
      Invoke-WebRequest -Uri $Url -OutFile $OutFile -UseBasicParsing -TimeoutSec 120
      return
    }
    $req.UserAgent = "runbox-installer/$VerLabel"
    $req.AllowAutoRedirect = $true
    $req.Timeout = 15000
    $req.ReadWriteTimeout = 30000
    $resp = $req.GetResponse()
    if ($null -eq $resp) {
      throw "Empty HTTP response from $Url"
    }
    $total = $resp.ContentLength
    $inStream = $resp.GetResponseStream()
    if ($null -eq $inStream) {
      throw "Empty HTTP stream from $Url"
    }
    $outStream = [System.IO.File]::Create($OutFile)
    $buf = New-Object byte[] 65536
    $readTotal = 0L
    while (($n = $inStream.Read($buf, 0, $buf.Length)) -gt 0) {
      $outStream.Write($buf, 0, $n)
      $readTotal += $n
      if ($total -gt 0) {
        $pct = [int](($readTotal * 100) / $total)
        if ($pct -gt 100) { $pct = 100 }
        $mbCur = [math]::Round($readTotal / 1MB, 1)
        $mbTot = [math]::Round($total / 1MB, 1)
        Write-Progress -Activity $Activity -Status "$mbCur / $mbTot MB ($pct%)" -PercentComplete $pct
      }
    }
    Write-Progress -Activity $Activity -Completed
  } finally {
    if ($null -ne $outStream) { try { $outStream.Dispose() } catch {} }
    if ($null -ne $inStream)  { try { $inStream.Dispose()  } catch {} }
    if ($null -ne $resp)      { try { $resp.Close()        } catch {} }
  }
}

function Download-RunboxZip([string]$ZipName, [string]$DestZip, [string]$TagLabel, [string]$VerLabel, [string]$SelectedMirror, [string]$GtRepo, [string]$GhRepo) {
  $downloadFromBase = {
    param([string]$BaseUrl)
    $act = Format-Msg "dlAct" @($ZipName)
    Download-FileWithProgress -Url "$BaseUrl/$ZipName" -OutFile $DestZip -Activity $act -VerLabel $VerLabel
    $sumsTxt = ""
    try {
      $sumsResp = Invoke-RestMethod -Uri "$BaseUrl/SHA256SUMS" -TimeoutSec 10
      if ($null -ne $sumsResp) {
        $sumsTxt = [string]$sumsResp
      }
    } catch {}
    if (-not [string]::IsNullOrEmpty($sumsTxt)) {
      foreach ($line in ($sumsTxt -split "`r?`n")) {
        $trimmed = Safe-Trim $line
        if (-not $trimmed) { continue }
        $tokens = $trimmed -split "\s+"
        if ($tokens.Count -ge 2 -and $tokens[1] -eq $ZipName) {
          $hashObj = Get-FileHash -Path $DestZip -Algorithm SHA256
          $actual = if ($null -ne $hashObj) { Safe-Lower $hashObj.Hash } else { "" }
          $expected = Safe-Lower $tokens[0]
          if ($expected -and ($actual -ne $expected)) {
            throw "SHA-256 mismatch for $ZipName (expected $expected, got $actual)"
          }
        }
      }
    }
  }

  $giteeBase  = "https://gitee.com/$GtRepo/releases/download/$TagLabel"
  $githubBase = "https://github.com/$GhRepo/releases/download/$TagLabel"

  if ($SelectedMirror -eq "cn") {
    try {
      & $downloadFromBase $giteeBase
      return
    } catch {
      Write-Note (Format-Msg "fbGh" @("$_"))
      & $downloadFromBase $githubBase
    }
  } else {
    try {
      & $downloadFromBase $githubBase
      return
    } catch {
      Write-Note (Format-Msg "fbGt")
      & $downloadFromBase $giteeBase
    }
  }
}

try {
  try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
  } catch {}

  $GitHubRepo = if ($env:RUNBOX_GITHUB_REPO) { Safe-Trim $env:RUNBOX_GITHUB_REPO } else { "xy200303/runbox" }
  $GiteeRepo  = if ($env:RUNBOX_GITEE_REPO)  { Safe-Trim $env:RUNBOX_GITEE_REPO }  else { "xiaoyun2003/runbox" }
  if ($ChinaMirror) { $Mirror = "cn" }

  # Null-safe OS architecture detection without .NET RuntimeInformation dependencies.
  $GoArch = "amd64"
  if ("$($env:PROCESSOR_ARCHITEW6432)$($env:PROCESSOR_ARCHITECTURE)" -match "ARM64") {
    $GoArch = "arm64"
  }

  $IsAdmin = $false
  try {
    $winId = [Security.Principal.WindowsIdentity]::GetCurrent()
    if ($null -ne $winId) {
      $winPrincipal = New-Object Security.Principal.WindowsPrincipal($winId)
      if ($null -ne $winPrincipal) {
        $IsAdmin = [bool]$winPrincipal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
      }
    }
  } catch {
    $IsAdmin = $false
  }

  $userHome = if ($HOME) { $HOME } elseif ($env:USERPROFILE) { $env:USERPROFILE } else { "C:\Users\Default" }
  $pfRoot   = if ($env:ProgramFiles) { $env:ProgramFiles } else { "C:\Program Files" }
  $pdRoot   = if ($env:ProgramData)  { $env:ProgramData }  else { "C:\ProgramData" }
  $laRoot   = if ($env:LOCALAPPDATA) { $env:LOCALAPPDATA } else { Join-Path $userHome "AppData\Local" }

  $sysInstallDir = Join-Path $pfRoot "Runbox"
  $sysDataRoot   = Join-Path $pdRoot "Runbox"
  $sysExe        = Join-Path $sysInstallDir "runbox.exe"
  $sysEnv        = Join-Path $sysDataRoot "runboxd.env"

  $usrInstallDir = Join-Path $laRoot "Programs\Runbox"
  $usrDataRoot   = Join-Path $laRoot "Runbox"
  $usrExe        = Join-Path $usrInstallDir "runbox.exe"
  $usrEnv        = Join-Path $usrDataRoot "runboxd.env"

  if ($IsAdmin) {
    $InstallDir = $sysInstallDir
    $DataRoot   = $sysDataRoot
    $PathTarget = [System.EnvironmentVariableTarget]::Machine
  } else {
    $InstallDir = $usrInstallDir
    $DataRoot   = $usrDataRoot
    $PathTarget = [System.EnvironmentVariableTarget]::User
  }
  $EnvFile   = Join-Path $DataRoot "runboxd.env"
  $RunboxExe = Join-Path $InstallDir "runbox.exe"

  # Keep InstallDir, DataRoot, EnvFile, and PathTarget aligned when an existing installation is present.
  if (-not (Test-Path $RunboxExe)) {
    if (Test-Path $sysExe) {
      $InstallDir = $sysInstallDir
      $DataRoot   = $sysDataRoot
      $EnvFile    = $sysEnv
      $RunboxExe  = $sysExe
      $PathTarget = if ($IsAdmin) { [System.EnvironmentVariableTarget]::Machine } else { [System.EnvironmentVariableTarget]::User }
    } elseif ((Test-Path $usrExe) -and (Test-Path $usrEnv)) {
      $InstallDir = $usrInstallDir
      $DataRoot   = $usrDataRoot
      $EnvFile    = $usrEnv
      $RunboxExe  = $usrExe
      $PathTarget = [System.EnvironmentVariableTarget]::User
    } else {
      $cmd = Get-Command runbox.exe -ErrorAction SilentlyContinue
      if ($null -ne $cmd -and $cmd.Source -and (Test-Path $cmd.Source)) {
        $RunboxExe  = $cmd.Source
        $InstallDir = Split-Path $RunboxExe -Parent
        $normInst   = Safe-Lower (Safe-TrimSlash $InstallDir)
        $normLa     = Safe-Lower (Safe-TrimSlash $laRoot)
        $normPf     = Safe-Lower (Safe-TrimSlash $pfRoot)
        if ($normLa -and ($normInst -like "$normLa*")) {
          $DataRoot   = $usrDataRoot
          $EnvFile    = $usrEnv
          $PathTarget = [System.EnvironmentVariableTarget]::User
        } elseif ($normPf -and ($normInst -like "$normPf*")) {
          $DataRoot   = $sysDataRoot
          $EnvFile    = $sysEnv
        } elseif (Test-Path (Join-Path $InstallDir "runboxd.env")) {
          $DataRoot   = $InstallDir
          $EnvFile    = Join-Path $InstallDir "runboxd.env"
        }
      }
    }
  }

  $InstalledVer = ""
  if (Test-Path $RunboxExe) {
    try {
      $verOut = (& $RunboxExe version 2>$null) -join ""
      $InstalledVer = Normalize-Ver $verOut
    } catch {
      $InstalledVer = ""
    }
  }

  $ExplicitConfig = [bool]($Port -or $AdminPort -or $Role -or $Image -or $Controller -or $JoinToken -or $Advertise)
  $UseWizard = (-not $NonInteractive) -and ($Interactive -or $Reconfigure -or (-not $ExplicitConfig))

  Write-Step (Format-Msg "step1")
  if ($Mirror -eq "auto") {
    try {
      $gtRel = Invoke-RestMethod -Uri "https://gitee.com/api/v5/repos/$GiteeRepo/releases/latest" -TimeoutSec 4
      if ($null -ne $gtRel -and $gtRel.tag_name) {
        $Mirror = "cn"
        if (-not $Version) { $Version = Safe-Trim $gtRel.tag_name }
      }
    } catch {
      try {
        $ghRel = Invoke-RestMethod -Uri "https://api.github.com/repos/$GitHubRepo/releases/latest" -TimeoutSec 4
        if ($null -ne $ghRel -and $ghRel.tag_name) {
          $Mirror = "global"
          if (-not $Version) { $Version = Safe-Trim $ghRel.tag_name }
        }
      } catch {
        $Mirror = "cn"
      }
    }
    if ($Mirror -eq "auto") { $Mirror = "cn" }
  } elseif ($Mirror -eq "cn" -and (-not $Version)) {
    try {
      $gtRel = Invoke-RestMethod -Uri "https://gitee.com/api/v5/repos/$GiteeRepo/releases/latest" -TimeoutSec 5
      if ($null -ne $gtRel -and $gtRel.tag_name) { $Version = Safe-Trim $gtRel.tag_name }
    } catch {}
  } elseif ($Mirror -eq "global" -and (-not $Version)) {
    try {
      $ghRel = Invoke-RestMethod -Uri "https://api.github.com/repos/$GitHubRepo/releases/latest" -TimeoutSec 5
      if ($null -ne $ghRel -and $ghRel.tag_name) { $Version = Safe-Trim $ghRel.tag_name }
    } catch {}
  }

  if (-not (Safe-Trim $Version)) { $Version = $DefaultVersion }
  $VerNum = Normalize-Ver $Version
  if (-not $VerNum) { $VerNum = Normalize-Ver $DefaultVersion }
  $Tag = "v$VerNum"

  if ($Mirror -eq "cn") {
    Write-Ok (Format-Msg "mirrorCn" @($Tag))
  } else {
    Write-Ok (Format-Msg "mirrorGlb" @($Tag))
  }

  $PortArgs = @()
  if ($Port)      { $PortArgs += @("--port", $Port) }
  if ($AdminPort) { $PortArgs += @("--admin-port", $AdminPort) }

  # Detect existing installation: either show Already-Installed TUI menu or perform lossless upgrade.
  $IsUpgrade = $false
  if ($InstalledVer -and (Test-Path $EnvFile)) {
    if (($InstalledVer -eq $VerNum) -and (-not $Force)) {
      if ($ExplicitConfig) {
        Write-Ok (Format-Msg "updCfg" @($InstalledVer))
      } elseif ($UseWizard -and (-not $Reconfigure)) {
        & $RunboxExe setup --already-installed --env-file $EnvFile @PortArgs
        exit $LASTEXITCODE
      } elseif ($Reconfigure) {
        & $RunboxExe setup --env-file $EnvFile @PortArgs
        exit $LASTEXITCODE
      } else {
        Write-Ok (Format-Msg "upToDate" @($InstalledVer))
        exit 0
      }
    } else {
      if ((-not $IsAdmin) -and ((Safe-Lower $InstallDir) -eq (Safe-Lower $sysInstallDir))) {
        throw (Format-Msg "needAdmin" @($InstallDir))
      }
      $IsUpgrade = $true
      Write-Ok (Format-Msg "upgMode" @($InstalledVer, $EnvFile))
    }
  }

  Write-Step (Format-Msg "step2")
  $PipeExists = Test-Path "\\.\pipe\docker_engine"
  if ($PipeExists) {
    Write-Ok (Format-Msg "pipeOk")
  } else {
    $DockerDesktopExe = Join-Path $pfRoot "Docker\Docker\Docker Desktop.exe"
    if (Test-Path $DockerDesktopExe) {
      Write-Note (Format-Msg "startDd")
      Start-Process -FilePath $DockerDesktopExe | Out-Null
    } else {
      Write-Note (Format-Msg "noDd")
    }
  }

  if (-not ($InstalledVer -eq $VerNum -and $ExplicitConfig -and (-not $Force))) {
    $ZipName = "runbox_${VerNum}_windows_${GoArch}.zip"
    Write-Step (Format-Msg "step3" @($ZipName))
    $randSuffix = ([System.IO.Path]::GetRandomFileName() -replace "[^a-zA-Z0-9]", "")
    $TempDir = Join-Path ([System.IO.Path]::GetTempPath()) ("runbox-install-" + $randSuffix)
    New-Item -ItemType Directory -Force -Path $TempDir | Out-Null
    try {
      $ZipPath = Join-Path $TempDir $ZipName
      Download-RunboxZip -ZipName $ZipName -DestZip $ZipPath -TagLabel $Tag -VerLabel $VerNum -SelectedMirror $Mirror -GtRepo $GiteeRepo -GhRepo $GitHubRepo
      Write-Ok (Format-Msg "dlOk")

      Write-Step (Format-Msg "step4" @($InstallDir))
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
          $rawEnv = ([string](Get-Content -Raw $exampleEnv)) -replace "/var/lib/runbox", ($DataRoot -replace "\\", "/")
          Set-Content -Path $EnvFile -Value $rawEnv -Encoding UTF8
        }
      }

      $curPath = [string][Environment]::GetEnvironmentVariable("Path", $PathTarget)
      $normTargetDir = Safe-TrimSlash $InstallDir
      $alreadyInPath = $false
      foreach ($pEntry in ($curPath -split ";")) {
        $cleanEntry = Safe-TrimSlash $pEntry
        if ($cleanEntry -and ($cleanEntry -ieq $normTargetDir)) {
          $alreadyInPath = $true
          break
        }
      }
      if (-not $alreadyInPath) {
        $newPath = if (Safe-Trim $curPath) { "$curPath;$InstallDir" } else { $InstallDir }
        [Environment]::SetEnvironmentVariable("Path", $newPath, $PathTarget)
        Write-Ok (Format-Msg "pathOk" @($InstallDir))
      }
      # Ensure the current PowerShell session can invoke `runbox` immediately too.
      $inSessionPath = $false
      foreach ($sEntry in (([string]$env:Path) -split ";")) {
        $cleanSEntry = Safe-TrimSlash $sEntry
        if ($cleanSEntry -and ($cleanSEntry -ieq $normTargetDir)) {
          $inSessionPath = $true
          break
        }
      }
      if (-not $inSessionPath) {
        $env:Path = if (Safe-Trim $env:Path) { "$env:Path;$InstallDir" } else { $InstallDir }
      }
    } finally {
      Remove-Item -Recurse -Force $TempDir -ErrorAction SilentlyContinue
    }
  }

  # Seamless upgrade flow when an existing installation was detected.
  if ($IsUpgrade -and (-not $ExplicitConfig) -and (-not $Reconfigure)) {
    if (Test-Path "\\.\pipe\docker_engine") {
      $envLines = Get-Content $EnvFile -ErrorAction SilentlyContinue
      $rawImgLine = ""
      if ($null -ne $envLines) {
        $rawImgLine = [string]($envLines | Where-Object { $_ -match "^RUNBOX_POOL_IMAGE=" } | Select-Object -First 1)
      }
      $curImg = Safe-Trim ($rawImgLine -replace "^RUNBOX_POOL_IMAGE=", "")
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
    Write-Ok (Format-Msg "upgDone" @($InstalledVer, $Tag))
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
} catch {
  $errMsg = if ($_.Exception -and $_.Exception.Message) { $_.Exception.Message } else { "$_" }
  $posMsg = if ($_.InvocationInfo -and $_.InvocationInfo.PositionMessage) { "`n" + $_.InvocationInfo.PositionMessage } else { "" }
  Write-Host ("`n  " + $Script:ErrGlyph + " " + (Format-Msg "errPrefix" @($errMsg)) + $posMsg) -ForegroundColor Red
  exit 1
}
