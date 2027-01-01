#Requires -Version 5.1
<#
.SYNOPSIS
  Runbox Windows host installer and lossless in-place upgrader (x64 & ARM64).

.DESCRIPTION
  Performs upfront privilege & Docker Desktop preflight checks (launching Docker
  Desktop in the user session if needed and requesting Windows UAC Administrator
  elevation automatically when invoked from a normal non-admin terminal),
  downloads Runbox from Gitee Release mainland China CDN or GitHub Release
  (SHA-256 verified), registers PATH and the RunboxDaemon Windows Service, and
  launches the Charm TUI setup wizard.

  With -WSL2, create a per-user Ubuntu distribution with its own Docker
  Engine and systemd service. Existing native installations stay untouched.

.EXAMPLE
  .\install.ps1 -WSL2 -Image minimal -Port 38099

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
  [switch]$UserScope,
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
  [switch]$AllowHttp,
  [switch]$ElevatedChild,
  [string]$CallerLocalAppData = "",
  [switch]$WSL2
)

$ErrorActionPreference = "Stop"
$DefaultVersion = "v0.6.16"

# Pure-ASCII Unicode message table so BOM-less `irm -OutFile` and `iex (irm ...)`
# render identically without mojibake on CP936 (GBK) and CP65001 (UTF-8) consoles.
$Script:Messages = @{
  wslEnable = "\u542f\u7528 Windows \u7684 WSL \u7ec4\u4ef6\uff0c\u9700\u8981\u7ba1\u7406\u5458\u6388\u6743 / Enabling WSL with administrator approval"
  wslReboot = "\u8bf7\u91cd\u542f Windows \u540e\u91cd\u65b0\u8fd0\u884c\u5b89\u88c5\u547d\u4ee4 / Restart Windows, then rerun the same install command."
  wslSetup = "\u51c6\u5907\u72ec\u7acb\u7684 Runbox WSL2 \u73af\u5883 / Preparing the dedicated Runbox WSL2 distribution"
  wslEngine = "\u5b89\u88c5 Linux Docker Engine \u548c Runbox v{0} / Installing Linux Docker Engine and Runbox v{0}"
  wslReady = "WSL2 \u5df2\u5c31\u7eea / WSL2 is ready \u00b7 Admin {0}/admin/"
  okMark       = "\u2713"
  errMark      = "\u2717"
  preflight    = "[\u9884\u68c0] \u68c0\u6d4b\u8fd0\u884c\u6743\u9650\u4e0e Docker \u72b6\u6001 / Preflight & Privilege Check"
  preStartDd   = "\u68c0\u6d4b\u5230 Docker Desktop \u5c1a\u672a\u8fd0\u884c\uff0c\u6b63\u5728\u5f53\u524d\u7528\u6237\u4f1a\u8bdd\u63d0\u524d\u542f\u52a8 Docker Desktop..."
  needUac      = "\u5f53\u524d\u7ec8\u7aef\u4e3a\u666e\u901a\u7528\u6237\u6743\u9650\u3002\u6ce8\u518c Windows \u670d\u52a1 (RunboxDaemon)\u3001\u914d\u7f6e\u7cfb\u7edf PATH \u4e0e\u7ba1\u7406\u5bb9\u5668\u670d\u52a1\u9700\u8981\u7ba1\u7406\u5458\u6743\u9650\u3002"
  askUac       = "\u6b63\u5728\u8bf7\u6c42 Windows UAC \u7ba1\u7406\u5458\u6388\u6743\uff08\u8bf7\u5728\u5f39\u7a97\u4e2d\u70b9\u51fb [\u662f]\uff1b\u82e5\u4ec5\u9700\u5f53\u524d\u7528\u6237\u76ee\u5f55\u514d\u63d0\u6743\u8fd0\u884c\uff0c\u8bf7\u52a0 -UserScope\uff09..."
  uacCanceled  = "\u672a\u83b7\u5f97\u7ba1\u7406\u5458\u6388\u6743\uff0c\u5b89\u88c5\u5df2\u53d6\u6d88\u3002\u8bf7\u91cd\u65b0\u8fd0\u884c\u5e76\u5728 UAC \u5f39\u7a97\u70b9\u51fb [\u662f]\uff0c\u6216\u6267\u884c .\\install.ps1 -UserScope \u4ee5\u7528\u6237\u76ee\u5f55\u6a21\u5f0f\u8fd0\u884c\u3002"
  uacDoneSync  = "\u7ba1\u7406\u5458\u5b89\u88c5\u6d41\u7a0b\u5df2\u5b8c\u6210\uff0c\u5f53\u524d\u7ec8\u7aef PATH \u5df2\u540c\u6b65\u5237\u65b0\u3002"
  migratedUser = "\u5df2\u505c\u6b62\u65e7\u7248\u7528\u6237\u6001\u540e\u53f0\u8fdb\u7a0b\u5e76\u5c06\u914d\u7f6e\u5e73\u6ed1\u8fc1\u79fb\u81f3\u7cfb\u7edf\u76ee\u5f55 ({0})"
  step1        = "[1/4] \u68c0\u6d4b\u7f51\u7edc\u4e0b\u8f7d\u6e90\u4e0e\u6700\u65b0\u53d1\u884c\u7248 / Checking mirror and latest version"
  mirrorCn     = "\u5df2\u542f\u7528\u56fd\u5185\u9ad8\u901f\u4e0b\u8f7d\u6e90 (Gitee CDN \u00b7 \u76ee\u6807\u7248\u672c {0})"
  mirrorGlb    = "\u5df2\u9009\u62e9\u5168\u7403\u4e0b\u8f7d\u6e90 (GitHub Release \u00b7 \u76ee\u6807\u7248\u672c {0})"
  updCfg       = "\u5df2\u5b89\u88c5\u6700\u65b0 Runbox v{0}\uff0c\u6b63\u5728\u66f4\u65b0\u914d\u7f6e\u53c2\u6570..."
  upToDate     = "\u5f53\u524d\u5df2\u5b89\u88c5\u6700\u65b0\u7248\u672c Runbox v{0}\uff0c\u65e0\u9700\u91cd\u590d\u5347\u7ea7\uff08\u52a0 -Force \u53ef\u5f3a\u5236\u91cd\u88c5\uff09\u3002"
  upgMode      = "\u68c0\u6d4b\u5230\u5df2\u5b89\u88c5 Runbox v{0} -> \u8fdb\u5165\u65e0\u635f\u5e73\u6ed1\u5347\u7ea7\u6a21\u5f0f\uff08\u4fdd\u7559 {1} \u4e0e\u5168\u90e8\u5de5\u4f5c\u533a\uff09"
  step2        = "[2/4] \u68c0\u67e5 Windows \u5bb9\u5668\u8fd0\u884c\u65f6 (Docker Desktop)"
  pipeReady    = "Docker Desktop \u5bb9\u5668\u5f15\u64ce ({0}) \u5df2\u5c31\u7eea"
  waitDd       = "\u6b63\u5728\u542f\u52a8\u5e76\u7b49\u5f85 Docker Desktop \u5bb9\u5668\u5f15\u64ce\u5c31\u7eea..."
  waitDdAct    = "\u7b49\u5f85 Docker Desktop \u5f15\u64ce\u542f\u52a8"
  ddReadyNow   = "Docker Desktop \u5bb9\u5668\u5f15\u64ce ({0}) \u5df2\u542f\u52a8\u5c31\u7eea"
  ddTimeout    = "\u7b49\u5f85 Docker Desktop \u5f15\u64ce\u8d85\u65f6\uff08WSL2 \u53ef\u80fd\u4ecd\u5728\u521d\u59cb\u5316\uff09\uff0c\u8bf7\u5f85 Docker Desktop \u663e\u793a Engine running \u540e\u6267\u884c runbox restart\u3002"
  noDd         = "\u5c1a\u672a\u68c0\u6d4b\u5230 Docker Desktop\u3002\u6c99\u7bb1\u5bb9\u5668\u8fd0\u884c\u4f9d\u8d56 Docker Desktop (\u53ef\u901a\u8fc7 'winget install Docker.DockerDesktop' \u5b89\u88c5)\u3002"
  dlAct        = "\u4e0b\u8f7d\u53d1\u884c\u5305 {0}"
  fbGh         = "Gitee Release \u6682\u4e0d\u53ef\u7528\uff0c\u81ea\u52a8\u56de\u9000 GitHub Release: {0}"
  fbGt         = "GitHub \u4e0b\u8f7d\u8d85\u65f6\uff0c\u81ea\u52a8\u5207\u6362 Gitee Release \u56fd\u5185\u6e90..."
  step3        = "[3/4] \u4e0b\u8f7d Windows \u53d1\u884c\u5305 {0}"
  dlOk         = "\u5b89\u88c5\u5305\u4e0b\u8f7d\u5e76\u6821\u9a8c\u5b8c\u6210"
  step4        = "[4/4] \u5b89\u88c5\u7a0b\u5e8f\u5230 {0}"
  pathOk       = "\u5df2\u5c06 {0} \u6dfb\u52a0\u5230 PATH"
  upgDone      = "Runbox \u5df2\u4ece v{0} \u5e73\u6ed1\u5347\u7ea7\u81f3 {1}\uff08\u539f\u6709\u914d\u7f6e\u3001\u7aef\u53e3\u3001\u5bc6\u94a5\u4e0e\u5de5\u4f5c\u533a\u5b8c\u6574\u4fdd\u7559\uff09"
  needAdmin    = "\u68c0\u6d4b\u5230\u7cfb\u7edf\u76ee\u5f55\u5b89\u88c5 ({0})\uff0c\u8bf7\u4f7f\u7528\u7ba1\u7406\u5458\u6743\u9650 PowerShell \u6267\u884c\u5347\u7ea7\u3002"
  elevPause    = "\u6309 Enter \u952e\u5173\u95ed\u6b64\u7ba1\u7406\u5458\u5b89\u88c5\u7a97\u53e3\u5e76\u8fd4\u56de\u539f\u7ec8\u7aef / Press Enter to close and return"
  errPrefix    = "\u5b89\u88c5\u811a\u672c\u6267\u884c\u51fa\u9519: {0}"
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

function Quote-WinArg([string]$Val) {
  $escaped = ([string]$Val) -replace '"', '\"'
  return ('"' + $escaped + '"')
}

$Script:OkGlyph  = Format-Msg "okMark"
$Script:ErrGlyph = Format-Msg "errMark"

function Write-Step([string]$Msg) { Write-Host "`n==> $Msg" -ForegroundColor Cyan }
function Write-Ok([string]$Msg)   { Write-Host "  $($Script:OkGlyph) $Msg" -ForegroundColor Green }
function Write-Note([string]$Msg) { Write-Host "  ! $Msg" -ForegroundColor Yellow }

function Protect-RunboxConfig([string]$Path, [bool]$PerUser) {
  # Protect a new empty file before writing tokens. Keep the DACL independent
  # of the default Users permissions inherited from ProgramData.
  if (-not (Test-Path -LiteralPath $Path)) {
    [IO.File]::Open($Path, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None).Dispose()
  }
  $item = Get-Item -LiteralPath $Path -Force
  if ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) -or $item.LinkType) {
    throw "Expected an unlinked Runbox configuration file at $Path"
  }
  $sddl = "D:P(A;;FA;;;SY)(A;;FA;;;BA)"
  if ($PerUser) {
    $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
    $sddl += "(A;;FA;;;$sid)"
  }
  # Use the platform file APIs so Windows PowerShell 5.1 also works when
  # launched from PowerShell 7 with a different PSModulePath.
  $acl = [Security.AccessControl.FileSecurity]::new()
  $acl.SetSecurityDescriptorSddlForm($sddl, [Security.AccessControl.AccessControlSections]::Access)
  if ($PSVersionTable.PSEdition -eq 'Desktop') {
    [IO.File]::SetAccessControl($Path, $acl)
  } else {
    [IO.FileSystemAclExtensions]::SetAccessControl($item, $acl)
  }
}

function Invoke-RunboxCommand {
  & $RunboxExe @args
  $code = $LASTEXITCODE
  # Older CLIs may replace the file with one inheriting directory permissions.
  if (Test-Path -LiteralPath $EnvFile) {
    Protect-RunboxConfig $EnvFile ([bool]$UserScope)
  }
  if ($code -ne 0) { throw "runbox $($args[0]) failed with exit code $code" }
}

function Complete-AndExit([int]$Code) {
  if ($ElevatedChild -and (-not $NonInteractive)) {
    try {
      Write-Host ""
      $null = Read-Host (Format-Msg "elevPause")
    } catch {}
  }
  exit $Code
}

function Test-DockerPipePing([string]$PipeName) {
  $pipe = $null
  try {
    if (-not (Test-Path "\\.\pipe\$PipeName")) { return $false }
    $pipe = New-Object System.IO.Pipes.NamedPipeClientStream(".", $PipeName, [System.IO.Pipes.PipeDirection]::InOut)
    if ($null -eq $pipe) { return $false }
    $pipe.Connect(1200)
    $reqBytes = [System.Text.Encoding]::ASCII.GetBytes("GET /_ping HTTP/1.0`r`nHost: docker`r`n`r`n")
    $pipe.Write($reqBytes, 0, $reqBytes.Length)
    $pipe.Flush()
    $buf = New-Object byte[] 256
    $n = $pipe.Read($buf, 0, $buf.Length)
    if ($n -le 0) { return $false }
    $resp = [System.Text.Encoding]::ASCII.GetString($buf, 0, $n)
    return [bool]($resp -match "HTTP/1\.[01]\s+200")
  } catch {
    return $false
  } finally {
    if ($null -ne $pipe) { try { $pipe.Dispose() } catch {} }
  }
}

function Test-DockerEngineReady() {
  if (Test-DockerPipePing "docker_engine") {
    return "//./pipe/docker_engine"
  }
  if (Test-DockerPipePing "dockerDesktopLinuxEngine") {
    return "//./pipe/dockerDesktopLinuxEngine"
  }
  return ""
}

function Find-DockerCliExe([string]$PfDir) {
  $cmd = Get-Command docker.exe -ErrorAction SilentlyContinue
  if ($null -ne $cmd -and $cmd.Source -and (Test-Path $cmd.Source)) {
    return $cmd.Source
  }
  $cand = Join-Path $PfDir "Docker\Docker\resources\bin\docker.exe"
  if (Test-Path $cand) { return $cand }
  return ""
}

function Find-DockerDesktopExe([string]$PfDir, [string]$LaDir, [string]$DockerCli) {
  $candidates = @(
    (Join-Path $PfDir "Docker\Docker\Docker Desktop.exe"),
    (Join-Path $LaDir "Docker\Docker Desktop.exe")
  )
  if ($DockerCli -and (Test-Path $DockerCli)) {
    $binDir = Split-Path $DockerCli -Parent
    if ($binDir) {
      $resDir = Split-Path $binDir -Parent
      if ($resDir) {
        $rootDir = Split-Path $resDir -Parent
        if ($rootDir) {
          $candidates += (Join-Path $rootDir "Docker Desktop.exe")
        }
      }
    }
  }
  $regPaths = @(
    "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Docker Desktop",
    "HKCU:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Docker Desktop"
  )
  foreach ($rp in $regPaths) {
    try {
      if (Test-Path $rp) {
        $prop = Get-ItemProperty $rp -ErrorAction SilentlyContinue
        if ($null -ne $prop) {
          if ($prop.InstallLocation) {
            $candidates += (Join-Path (Safe-Trim $prop.InstallLocation) "Docker Desktop.exe")
          }
          if ($prop.DisplayIcon) {
            $iconPath = ((Safe-Trim $prop.DisplayIcon) -replace '^"|"$|,.*$', "")
            if ($iconPath -like "*Docker Desktop.exe") {
              $candidates += $iconPath
            }
          }
        }
      }
    } catch {}
  }
  foreach ($c in $candidates) {
    if ($c -and (Test-Path $c)) { return $c }
  }
  return ""
}

function Start-DockerDesktopNonBlocking([string]$DdExe, [string]$DockerCli, [bool]$AdminMode) {
  $alreadyProc = Get-Process -Name "Docker Desktop" -ErrorAction SilentlyContinue
  if (-not $alreadyProc -and $DdExe -and (Test-Path $DdExe)) {
    $ddDir = Split-Path $DdExe -Parent
    if ($AdminMode -and $env:WINDIR -and (Test-Path (Join-Path $env:WINDIR "explorer.exe"))) {
      try {
        Start-Process -FilePath (Join-Path $env:WINDIR "explorer.exe") -ArgumentList @(Quote-WinArg $DdExe) | Out-Null
        return $true
      } catch {}
    }
    try {
      Start-Process -FilePath $DdExe -WorkingDirectory $ddDir | Out-Null
      return $true
    } catch {}
  }
  if ($DockerCli -and (Test-Path $DockerCli)) {
    try {
      Start-Process -FilePath $DockerCli -ArgumentList @("desktop", "start") -WindowStyle Hidden | Out-Null
      return $true
    } catch {}
  }
  return [bool]$alreadyProc
}

function Ensure-DockerEngine([string]$PfDir, [string]$LaDir, [bool]$AdminMode) {
  $ready = Test-DockerEngineReady
  if ($ready) {
    Write-Ok (Format-Msg "pipeReady" @($ready))
    return $ready
  }
  $dockerCli = Find-DockerCliExe -PfDir $PfDir
  $ddExe     = Find-DockerDesktopExe -PfDir $PfDir -LaDir $LaDir -DockerCli $dockerCli
  if ((-not $ddExe) -and (-not $dockerCli)) {
    Write-Note (Format-Msg "noDd")
    return ""
  }
  Write-Note (Format-Msg "waitDd")
  $null = Start-DockerDesktopNonBlocking -DdExe $ddExe -DockerCli $dockerCli -AdminMode $AdminMode

  $waitAct = Format-Msg "waitDdAct"
  $maxWait = 90
  $elapsed = 0
  while ($elapsed -lt $maxWait) {
    Start-Sleep -Seconds 2
    $elapsed += 2
    $pct = [int](($elapsed * 100) / $maxWait)
    if ($pct -gt 99) { $pct = 99 }
    Write-Progress -Activity $waitAct -Status "${elapsed}s / ${maxWait}s" -PercentComplete $pct
    $ready = Test-DockerEngineReady
    if ($ready) { break }
  }
  Write-Progress -Activity $waitAct -Completed
  if ($ready) {
    Write-Ok (Format-Msg "ddReadyNow" @($ready))
    return $ready
  }
  Write-Note (Format-Msg "ddTimeout")
  return ""
}

function Sync-CallerSessionPath() {
  $mPath = [string][Environment]::GetEnvironmentVariable("Path", [System.EnvironmentVariableTarget]::Machine)
  $uPath = [string][Environment]::GetEnvironmentVariable("Path", [System.EnvironmentVariableTarget]::User)
  $combined = @()
  $seen = @{}
  foreach ($part in (($mPath + ";" + $uPath) -split ";")) {
    $clean = Safe-TrimSlash $part
    if (-not $clean) { continue }
    if (($clean -like "*\Programs\Runbox") -and (-not (Test-Path (Join-Path $clean "runbox.exe")))) {
      continue
    }
    $key = Safe-Lower $clean
    if (-not $seen[$key]) {
      $seen[$key] = $true
      $combined += $clean
    }
  }
  if ($combined.Count -gt 0) {
    $env:Path = ($combined -join ";")
  }
}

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

# WSL distributions belong to the invoking Windows account. Only the OS
# prerequisite may run under UAC. Never elevate import or register a Win32 service.
function Initialize-WslPlatform {
  if (-not (Test-Path -LiteralPath $WslExe)) { throw "Windows 10/11 with WSL 2 support is required." }
  try { $wslVersion = (& $WslExe --version 2>$null) -join " " } catch { $wslVersion = "" }
  if (-not $wslVersion -or $LASTEXITCODE -ne 0) {
    Write-Step (Format-Msg "wslEnable")
    $install = Start-Process -FilePath $WslExe -ArgumentList "--install --no-distribution" -Verb RunAs -Wait -PassThru
    if ($install.ExitCode -notin @(0, 3010)) { throw "WSL installation failed ($($install.ExitCode))." }
    if ($install.ExitCode -eq 3010) { throw (Format-Msg "wslReboot") }
    $wslVersion = (& $WslExe --version 2>$null) -join " "
    if ($LASTEXITCODE -ne 0) { throw (Format-Msg "wslReboot") }
  }
  if (($wslVersion -replace '\x00','') -notmatch '(\d+\.\d+\.\d+)' -or [version]$Matches[1] -lt [version]"0.67.6") {
    throw "WSL with systemd support is required. Run wsl --update and retry."
  }
}

function Get-RunboxDistro {
  $key = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Lxss"
  if (-not (Test-Path -LiteralPath $key)) { return }
  foreach ($entry in (Get-ChildItem -LiteralPath $key)) {
    $distro = Get-ItemProperty -LiteralPath $entry.PSPath
    if ($distro.DistributionName -ne $WslName) { continue }
    $path = (Safe-TrimSlash $distro.BasePath) -replace '^\\\\\?\\',''
    if ($distro.Version -ne 2 -or $path -ne $WslRoot) {
      throw "A different distribution already owns the name $WslName. No changes were made."
    }
    return $distro
  }
}

function Import-RunboxUbuntu {
  $sha = @{
    amd64 = "e77b6f10c2590cef872b33ee9f635a0e3fd1f57fb074c0e52b5c7f56147a0c86"
    arm64 = "a91d5a93010193712d346d761372b7c9db6dfcf093893161c64ca107f05914f2"
  }
  $file = "ubuntu-base-24.04.5-base-$GoArch.tar.gz"
  $base = "https://cdimage.ubuntu.com"
  $cn = "https://mirrors.tuna.tsinghua.edu.cn/ubuntu-cdimage"
  $sources = if ($Mirror -eq "cn") { @($cn, $base) } else { @($base, $cn) }
  $archive = [IO.Path]::GetTempFileName()
  try {
    foreach ($source in $sources) {
      try {
        Download-FileWithProgress "$source/ubuntu-base/releases/24.04/release/$file" $archive $file $VerNum
        if ((Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -ne $sha[$GoArch]) {
          throw "SHA-256 mismatch for $file"
        }
        break
      } catch {
        if ($source -eq $sources[-1]) { throw }
        Write-Note "Retrying Ubuntu Base from $($sources[-1])"
      }
    }
    if (Test-Path -LiteralPath $WslRoot) {
      if ((Get-Item -LiteralPath $WslRoot).Attributes -band [IO.FileAttributes]::ReparsePoint -or
          (Get-ChildItem -LiteralPath $WslRoot -Force | Select-Object -First 1)) {
        throw "WSL location is already in use: $WslRoot"
      }
    }
    [void][IO.Directory]::CreateDirectory($WslRoot)
    & $WslExe --import $WslName $WslRoot $archive --version 2
    if ($LASTEXITCODE -ne 0) { throw "WSL import failed. Check virtualization and reboot if Windows requested it." }
    $created = Get-RunboxDistro
    if (-not $created) { throw "WSL did not register $WslName for the current user." }
    Set-Content -LiteralPath (Join-Path $WslRoot "runbox.id") -Value $created.PSChildName -Encoding ASCII
  } finally {
    Remove-Item -LiteralPath $archive -Force -ErrorAction SilentlyContinue
  }
}

# Send a fixed POSIX script over stdin. PowerShell 5.1 adds a final CRLF, so
# normalize embedded newlines and terminate with a comment. Pass data as argv.
function Invoke-RunboxLinux([string]$ScriptText, [string[]]$Arguments = @()) {
  ($ScriptText.Replace("`r", "") + "`n# end") |
    & $WslExe -d $WslName -u root --cd / --exec /bin/sh -seu -- @Arguments
  if ($LASTEXITCODE -ne 0) { throw "Runbox WSL setup failed (exit $LASTEXITCODE)." }
}

function Initialize-RunboxLinux {
  $boot = @'
. /etc/os-release
[ "$ID" = ubuntu ] && [ "$VERSION_ID" = 24.04 ] || exit 1
if test -f /etc/runbox-wsl-initialized; then exit 0; fi
export DEBIAN_FRONTEND=noninteractive
if [ "$1" = cn ]; then
    sed -i -e 's#http://\(archive\|security\).ubuntu.com/ubuntu/#http://mirrors.tuna.tsinghua.edu.cn/ubuntu/#g' \
           -e 's#http://ports.ubuntu.com/ubuntu-ports/#http://mirrors.tuna.tsinghua.edu.cn/ubuntu-ports/#g' \
           /etc/apt/sources.list.d/ubuntu.sources
fi
# Ubuntu signs the package index. Use its native Docker Engine and systemd.
apt-get -o Acquire::Retries=3 -o APT::Update::Error-Mode=any update </dev/null
apt-get install -y --no-install-recommends systemd systemd-sysv libpam-systemd dbus-user-session \
    kmod ca-certificates curl docker.io </dev/null
if ! command -v docker >/dev/null; then
    apt-get install -y --no-install-recommends docker-cli </dev/null
fi
apt-get clean
cat > /etc/wsl.conf <<'CONF'
[boot]
systemd=true
[automount]
enabled=false
[interop]
enabled=false
appendWindowsPath=false
CONF
touch /etc/runbox-wsl-initialized
echo RUNBOX_REBOOT
'@
  $reboot = $false
  Invoke-RunboxLinux $boot @($Mirror) | ForEach-Object {
    if ($_ -eq "RUNBOX_REBOOT") { $reboot = $true } else { Write-Host $_ }
  }
  if ($reboot) {
    & $WslExe --terminate $WslName
    if ($LASTEXITCODE -ne 0) { throw "Could not restart the Runbox distribution." }
  }
}

function Install-RunboxLinux {
  $install = @'
version=$1 mirror=$2 port=$3 image=$4 github=$5 gitee=$6 force=$7
export DEBIAN_FRONTEND=noninteractive
envfile=/etc/runbox/runboxd.env
test "$(cat /proc/1/comm)" = systemd || { echo "Enable WSL systemd and retry." >&2; exit 1; }
systemctl enable --now docker.service
install -d /usr/local/lib/runbox /etc/systemd/system/runboxd.service.d
cat > /usr/local/lib/runbox/check-engine <<'CHECK'
#!/bin/sh
set -eu
sock=/var/run/docker.sock
test -S "$sock" && test ! -L "$sock" || exit 1
engine=$(timeout 15 docker --host "unix://$sock" info --format '{{.OperatingSystem}}:{{.DockerRootDir}}')
case "$engine" in Ubuntu*:/var/lib/docker) ;; *) exit 1 ;; esac
CHECK
chmod 755 /usr/local/lib/runbox/check-engine
/usr/local/lib/runbox/check-engine || {
    echo "Local Docker Engine unavailable. Disable Docker Desktop integration for this distribution." >&2
    exit 1
}
cat > /etc/systemd/system/runboxd.service.d/engine.conf <<'UNIT'
[Unit]
Requires=docker.service
After=docker.service
[Service]
ExecStartPre=/usr/local/lib/runbox/check-engine
UNIT

installed=$(dpkg-query -W -f='${Version}' runbox 2>/dev/null || true)
if [ -n "$installed" ] && dpkg --compare-versions "$installed" gt "$version" && [ "$force" != 1 ]; then
    echo "Refusing to downgrade an existing Runbox installation. Specify -Version or -Force." >&2
    exit 1
fi
if [ "$installed" != "$version" ] || [ "$force" = 1 ] || ! test -x /usr/bin/runbox; then
    file="runbox_${version}_$(dpkg --print-architecture).deb"
    temp=$(mktemp -d)
    trap 'rm -rf "$temp"' EXIT
    cd "$temp"
    fetch() {
        base="$1/releases/download/v$version"
        curl --proto '=https' -fsSL --retry 2 --connect-timeout 12 "$base/SHA256SUMS" -o sums || return 1
        awk -v name="$file" '$2 == name {print $1 "  " name}' sums > expected
        test "$(wc -l < expected)" -eq 1 || return 1
        curl --proto '=https' -fsSL --retry 2 --connect-timeout 12 "$base/$file" -o "$file" || return 1
        sha256sum -c expected
    }
    if [ "$mirror" = cn ]; then
        fetch "$gitee" || fetch "$github"
    else
        fetch "$github" || fetch "$gitee"
    fi
    RUNBOX_SKIP_POSTINST_START=1 dpkg --force-confold -i "$file" </dev/null
    cd /
fi
test "$(runbox version)" = "$version"
if ! grep -qxF "RUNBOX_ADDR=127.0.0.1:$port" "$envfile"; then
    runbox mode server --port "127.0.0.1:$port"
fi
current=$(sed -n 's/^RUNBOX_POOL_IMAGE=//p' "$envfile")
if [ "$image" = auto ]; then
    image=$current
    if [ -z "$current" ] || echo "$current" | grep -Eq '^xy200303/runbox:v[0-9]+\.[0-9]+\.[0-9]+(-(minimal|toolbox))?$'; then
        case "$current" in
            *-minimal) image=minimal ;;
            *-toolbox) image=toolbox ;;
            *) image=full ;;
        esac
    fi
fi
if [ "$force" = 1 ] || [ "$installed" != "$version" ] || [ "$4" != auto ] ||
   ! docker --host unix:///var/run/docker.sock image inspect "$current" >/dev/null 2>&1; then
    set -- "$image" --save --docker-socket /var/run/docker.sock
    if [ "$mirror" = cn ]; then set -- "$@" --china-mirror; fi
    runbox pull "$@"
fi
systemctl daemon-reload
systemctl enable runboxd.service
runbox restart
curl -fsS --retry 8 --retry-delay 1 --max-time 5 "http://127.0.0.1:$port/ready" >/dev/null
'@
  Invoke-RunboxLinux $install @($VerNum, $Mirror, $ListenPort, $Tier, "https://github.com/$GitHubRepo", "https://gitee.com/$GiteeRepo", [int][bool]$Force)
}

function Test-RunboxPort([int]$Number) {
  $socket = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $Number)
  try {
    $socket.ExclusiveAddressUse = $true
    $socket.Start()
  } catch {
    throw "127.0.0.1:$Number is unavailable. Specify another port with -Port."
  } finally { $socket.Stop() }
}

function Wait-RunboxLocalhost([string]$Url) {
  for ($attempt = 0; $attempt -lt 15; $attempt++) {
    try {
      $response = Invoke-RestMethod -Uri "$Url/ready" -TimeoutSec 2 -MaximumRedirection 0
      if ($response.status -eq "ready") { return }
    } catch {}
    Start-Sleep -Seconds 1
  }
  throw "Cannot reach $Url/ready from Windows. Check WSL localhost forwarding and run wsl -d Runbox --cd / -- runbox status."
}

function Start-RunboxWslSession {
  # systemd services alone do not keep the WSL instance alive. Hold one
  # foreground command per distribution and relaunch it at user logon.
  $arguments = "-d $WslName -u root --cd / --exec /usr/bin/flock -n -E 42 /run/runbox-wsl.lock /usr/bin/sleep infinity"
  $session = Start-Process -FilePath $WslExe -ArgumentList $arguments -WindowStyle Hidden -PassThru
  if ($session.WaitForExit(800) -and $session.ExitCode -ne 42) {
    throw "Could not keep the Runbox WSL session running (exit $($session.ExitCode))."
  }
  $startup = '"{0}\System32\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -WindowStyle Hidden -Command "& ''{0}\System32\wsl.exe'' {1}"' -f $env:SystemRoot, $arguments
  $key = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Run"
  if (-not (Test-Path -LiteralPath $key)) { $null = New-Item -Path $key }
  $null = New-ItemProperty -LiteralPath $key -Name "RunboxWSL" -PropertyType String -Value $startup -Force
}

function Install-RunboxWsl {
  if ($Interactive -or $Reconfigure -or $AdminPort -or $Controller -or $JoinToken -or $Advertise -or
      $AllowHttp -or ($Role -and $Role -notin @("server", "standalone"))) {
    throw "-WSL2 installs a local standalone server with a unified port. Use -Port and -Image."
  }
  if ($Port -and ($Port -notmatch '^[1-9][0-9]{0,4}$' -or [int]$Port -gt 65535)) {
    throw "Use a port from 1 to 65535 with -WSL2."
  }
  $VerNum = if ($Version) { Normalize-Ver $Version } else { Normalize-Ver $DefaultVersion }
  if ($VerNum -notmatch '^[0-9]+\.[0-9]+\.[0-9]+$') { throw "Invalid Runbox version." }
  $Tier = if ($Image) { $Image } else { "auto" }
  if ($Tier -notmatch '^[a-z0-9][a-z0-9._/@:-]*$') { throw "Invalid image name." }
  foreach ($repo in @($GitHubRepo,$GiteeRepo)) {
    if ($repo -notmatch '^[a-z0-9_-][a-z0-9_.-]*/[a-z0-9_-][a-z0-9_.-]*$') { throw "Invalid release repository." }
  }
  if ($Mirror -eq "auto") {
    $Mirror = if ((Get-Culture).Name -eq "zh-CN") { "cn" } else { "global" }
  }
  $WslName = "Runbox"
  $WslRoot = Join-Path $laRoot "Runbox\WSL"
  $systemDir = if ([Environment]::Is64BitProcess) { "System32" } else { "Sysnative" }
  $WslExe = Join-Path $env:SystemRoot "$systemDir\wsl.exe"
  $existing = Get-RunboxDistro
  $ListenPort = if ($Port) { $Port } else { "38099" }
  if ($existing) {
    $marker = Join-Path $WslRoot "runbox.id"
    if (-not (Test-Path -LiteralPath $marker) -or (Safe-Trim (Get-Content -LiteralPath $marker -Raw)) -ne $existing.PSChildName) {
      throw "This WSL distribution is not managed by this installer."
    }
  } else { Test-RunboxPort $ListenPort }

  Write-Step (Format-Msg "wslSetup")
  Initialize-WslPlatform
  if (-not $existing) {
    Import-RunboxUbuntu
  } else {
    $previous = Invoke-RunboxLinux @'
if [ -f /etc/runbox/runboxd.env ]; then
    file=/etc/runbox/runboxd.env
    grep -qx 'RUNBOX_ROLE=server' "$file" && grep -qx 'RUNBOX_DOCKER_SOCKET=/var/run/docker.sock' "$file" &&
        grep -qx 'RUNBOX_ADMIN_ADDR=' "$file" && grep -qx 'RUNBOX_ROOT=/var/lib/runbox' "$file" ||
        { echo "Refusing to overwrite a customized service. Use the Linux CLI." >&2; exit 1; }
    sed -n 's/^RUNBOX_ADDR=127\.0\.0\.1:\([0-9]*\)$/\1/p' /etc/runbox/runboxd.env
fi
'@
    if ($previous -and ($previous -notmatch '^[1-9][0-9]{0,4}$' -or [int]$previous -gt 65535)) {
      throw "Invalid Runbox port in the existing Linux configuration."
    }
    if (-not $Port -and $previous) { $ListenPort = $previous }
    if ($ListenPort -ne $previous) { Test-RunboxPort $ListenPort }
  }
  Initialize-RunboxLinux
  Write-Step (Format-Msg "wslEngine" @($VerNum))
  Install-RunboxLinux
  $url = "http://127.0.0.1:$ListenPort"
  Wait-RunboxLocalhost $url
  Start-RunboxWslSession
  Write-Ok (Format-Msg "wslReady" @($url))
  Write-Host "  wsl -d Runbox --cd / -- runbox status"
  Write-Host "  wsl -d Runbox --cd / -- runbox token"
}

try {
  try {
    $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
    [Console]::InputEncoding  = $utf8NoBom
    [Console]::OutputEncoding = $utf8NoBom
    $OutputEncoding = $utf8NoBom
  } catch {}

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

  if ($WSL2) {
    $originalEncoding = $env:WSL_UTF8
    try {
      $env:WSL_UTF8 = "1"
      Install-RunboxWsl
    } finally { $env:WSL_UTF8 = $originalEncoding }
    Complete-AndExit 0
  }

  # Upfront Preflight when run from a normal (non-Administrator) terminal:
  # 1. Pre-start Docker Desktop under the normal user's desktop session if it isn't running yet.
  # 2. Request Windows UAC Administrator elevation so RunboxDaemon Windows Service & Machine PATH work natively.
  if ((-not $IsAdmin) -and (-not $UserScope)) {
    if ($ElevatedChild) { throw "Windows administrator approval was not granted." }
    Write-Step (Format-Msg "preflight")
    if (-not (Test-DockerEngineReady)) {
      $preCli = Find-DockerCliExe -PfDir $pfRoot
      $preDd  = Find-DockerDesktopExe -PfDir $pfRoot -LaDir $laRoot -DockerCli $preCli
      if ($preDd -or $preCli) {
        Write-Note (Format-Msg "preStartDd")
        $null = Start-DockerDesktopNonBlocking -DdExe $preDd -DockerCli $preCli -AdminMode $false
      }
    }

    Write-Note (Format-Msg "needUac")
    Write-Note (Format-Msg "askUac")

    $psExe = ""
    try {
      $curProc = [System.Diagnostics.Process]::GetCurrentProcess()
      if ($null -ne $curProc -and $null -ne $curProc.MainModule -and $curProc.MainModule.FileName) {
        $psExe = $curProc.MainModule.FileName
      }
    } catch {}
    if (-not $psExe -or (-not (Test-Path $psExe))) {
      $candPwsh = Join-Path $PSHOME "pwsh.exe"
      $candPs5  = Join-Path $PSHOME "powershell.exe"
      if (Test-Path $candPwsh) { $psExe = $candPwsh }
      elseif (Test-Path $candPs5) { $psExe = $candPs5 }
      else { $psExe = "powershell.exe" }
    }

    $tempScript = ""
    $scriptToRun = $PSCommandPath
    if ((-not $scriptToRun) -or (-not (Test-Path $scriptToRun))) {
      $randTmp = ([System.IO.Path]::GetRandomFileName() -replace "[^a-zA-Z0-9]", "")
      $tempScript = Join-Path ([System.IO.Path]::GetTempPath()) ("runbox-uac-" + $randTmp + ".ps1")
      $sbText = [string]$MyInvocation.MyCommand.ScriptBlock
      [System.IO.File]::WriteAllText($tempScript, $sbText, [System.Text.Encoding]::ASCII)
      $scriptToRun = $tempScript
    }

    $childArgs = @(
      "-NoProfile",
      "-ExecutionPolicy", "Bypass",
      "-File", (Quote-WinArg $scriptToRun),
      "-ElevatedChild",
      "-CallerLocalAppData", (Quote-WinArg $laRoot)
    )
    if ($Interactive)    { $childArgs += "-Interactive" }
    if ($NonInteractive) { $childArgs += "-NonInteractive" }
    if ($Reconfigure)    { $childArgs += "-Reconfigure" }
    if ($Force)          { $childArgs += "-Force" }
    if ($ChinaMirror)    { $childArgs += "-ChinaMirror" }
    if ($AllowHttp)      { $childArgs += "-AllowHttp" }
    if ($Mirror -and $Mirror -ne "auto") { $childArgs += @("-Mirror", (Quote-WinArg $Mirror)) }
    if ($Lang)       { $childArgs += @("-Lang",       (Quote-WinArg $Lang)) }
    if ($Port)       { $childArgs += @("-Port",       (Quote-WinArg $Port)) }
    if ($AdminPort)  { $childArgs += @("-AdminPort",  (Quote-WinArg $AdminPort)) }
    if ($Version)    { $childArgs += @("-Version",    (Quote-WinArg $Version)) }
    if ($Role)       { $childArgs += @("-Role",       (Quote-WinArg $Role)) }
    if ($Image)      { $childArgs += @("-Image",      (Quote-WinArg $Image)) }
    if ($Controller) { $childArgs += @("-Controller", (Quote-WinArg $Controller)) }
    if ($JoinToken)  { $childArgs += @("-JoinToken",  (Quote-WinArg $JoinToken)) }
    if ($Advertise)  { $childArgs += @("-Advertise",  (Quote-WinArg $Advertise)) }

    $elevProc = $null
    try {
      try {
        $elevProc = Start-Process -FilePath $psExe -Verb RunAs -ArgumentList ($childArgs -join " ") -Wait -PassThru
      } catch {
        Write-Host ""
        Write-Note (Format-Msg "uacCanceled")
        exit 1
      }
    } finally {
      if ($tempScript -and (Test-Path $tempScript)) {
        Remove-Item -Force $tempScript -ErrorAction SilentlyContinue
      }
    }

    Sync-CallerSessionPath
    $exitCode = if ($null -ne $elevProc) { [int]$elevProc.ExitCode } else { 0 }
    if ($exitCode -eq 0) {
      Write-Ok (Format-Msg "uacDoneSync")
      $sysInstalledExe = Join-Path $pfRoot "Runbox\runbox.exe"
      if (Test-Path $sysInstalledExe) {
        try { & $sysInstalledExe status } catch {}
      }
    }
    exit $exitCode
  }

  $sysInstallDir = Join-Path $pfRoot "Runbox"
  $sysDataRoot   = Join-Path $pdRoot "Runbox"
  $sysExe        = Join-Path $sysInstallDir "runbox.exe"
  $sysEnv        = Join-Path $sysDataRoot "runboxd.env"

  $origUserLa    = if ($CallerLocalAppData) { $CallerLocalAppData } else { $laRoot }
  $usrInstallDir = Join-Path $origUserLa "Programs\Runbox"
  $usrDataRoot   = Join-Path $origUserLa "Runbox"
  $usrExe        = Join-Path $usrInstallDir "runbox.exe"
  $usrEnv        = Join-Path $usrDataRoot "runboxd.env"

  if ($IsAdmin -and (-not $UserScope)) {
    $InstallDir = $sysInstallDir
    $DataRoot   = $sysDataRoot
    $PathTarget = [System.EnvironmentVariableTarget]::Machine
    $EnvFile    = $sysEnv
    $RunboxExe  = $sysExe

    # Cleanly migrate any legacy user-scope background process & config into the system service directory.
    $legacyPidFile = Join-Path $usrDataRoot "runboxd.pid"
    $didStopLegacy = $false
    if (Test-Path $legacyPidFile) {
      try {
        $rawPid = Safe-Trim (Get-Content -Raw $legacyPidFile -ErrorAction SilentlyContinue)
        if ($rawPid -match "^\d+$") {
          $pObj = Get-Process -Id ([int]$rawPid) -ErrorAction SilentlyContinue
          if ($null -ne $pObj -and (Safe-Lower $pObj.ProcessName) -eq "runboxd") {
            Stop-Process -Id ([int]$rawPid) -Force -ErrorAction SilentlyContinue
            $didStopLegacy = $true
          }
        }
      } catch {}
      Remove-Item -Force $legacyPidFile -ErrorAction SilentlyContinue
    }
    $normUsrInst = Safe-Lower (Safe-TrimSlash $usrInstallDir)
    if ($normUsrInst) {
      $runningDaemons = Get-Process -Name "runboxd" -ErrorAction SilentlyContinue
      foreach ($rd in $runningDaemons) {
        try {
          if ($null -ne $rd -and $rd.Path -and ((Safe-Lower $rd.Path) -like "$normUsrInst*")) {
            Stop-Process -Id $rd.Id -Force -ErrorAction SilentlyContinue
            $didStopLegacy = $true
          }
        } catch {}
      }
    }
    $didMigrateEnv = $false
    if ((-not (Test-Path $sysEnv)) -and (Test-Path $usrEnv)) {
      New-Item -ItemType Directory -Force -Path $sysDataRoot | Out-Null
      $legacyRaw = [string](Get-Content -Raw $usrEnv)
      $sysRootSlash = ($sysDataRoot -replace "\\", "/")
      $migratedRaw = $legacyRaw -replace "(?m)^RUNBOX_ROOT=.*$", ("RUNBOX_ROOT=" + $sysRootSlash)
      Protect-RunboxConfig $sysEnv $false
      Set-Content -LiteralPath $sysEnv -Value $migratedRaw -Encoding UTF8
      $didMigrateEnv = $true
    }
    if (Test-Path $usrInstallDir) {
      Remove-Item -Force (Join-Path $usrInstallDir "runbox.exe") -ErrorAction SilentlyContinue
      Remove-Item -Force (Join-Path $usrInstallDir "runboxd.exe") -ErrorAction SilentlyContinue
      try {
        $uCurPath = [string][Environment]::GetEnvironmentVariable("Path", [System.EnvironmentVariableTarget]::User)
        if ($uCurPath) {
          $keptUserPaths = @()
          $removedShadow = $false
          foreach ($up in ($uCurPath -split ";")) {
            $trimmedUp = Safe-TrimSlash $up
            if (-not $trimmedUp) { continue }
            if ((Safe-Lower $trimmedUp) -eq $normUsrInst) {
              $removedShadow = $true
              continue
            }
            $keptUserPaths += $up
          }
          if ($removedShadow) {
            [Environment]::SetEnvironmentVariable("Path", ($keptUserPaths -join ";"), [System.EnvironmentVariableTarget]::User)
          }
        }
      } catch {}
    }
    if ($didStopLegacy -or $didMigrateEnv) {
      Write-Ok (Format-Msg "migratedUser" @($sysDataRoot))
    }
  } else {
    $InstallDir = $usrInstallDir
    $DataRoot   = $usrDataRoot
    $PathTarget = [System.EnvironmentVariableTarget]::User
    $EnvFile    = $usrEnv
    $RunboxExe  = $usrExe
  }

  if (Test-Path -LiteralPath $EnvFile) {
    Protect-RunboxConfig $EnvFile ([bool]$UserScope)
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

  # Always verify and auto-start Docker Desktop BEFORE launching setup/upgrade!
  Write-Step (Format-Msg "step2")
  $ReadyDockerPipe = Ensure-DockerEngine -PfDir $pfRoot -LaDir $origUserLa -AdminMode $IsAdmin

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
        Invoke-RunboxCommand setup --already-installed --env-file $EnvFile @PortArgs
        Complete-AndExit 0
      } elseif ($Reconfigure) {
        Invoke-RunboxCommand setup --env-file $EnvFile @PortArgs
        Complete-AndExit 0
      } else {
        Write-Ok (Format-Msg "upToDate" @($InstalledVer))
        Complete-AndExit 0
      }
    } else {
      if ((-not $IsAdmin) -and ((Safe-Lower $InstallDir) -eq (Safe-Lower $sysInstallDir))) {
        throw (Format-Msg "needAdmin" @($InstallDir))
      }
      $IsUpgrade = $true
      Write-Ok (Format-Msg "upgMode" @($InstalledVer, $EnvFile))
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
        Invoke-RunboxCommand stop --env-file $EnvFile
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
          Protect-RunboxConfig $EnvFile ([bool]$UserScope)
          Set-Content -LiteralPath $EnvFile -Value $rawEnv -Encoding UTF8
        }
      }
      if ($ReadyDockerPipe -eq "//./pipe/dockerDesktopLinuxEngine" -and (-not (Test-DockerPipePing "docker_engine")) -and (Test-Path $EnvFile)) {
        $curEnvRaw = [string](Get-Content -Raw $EnvFile)
        if ($curEnvRaw -match "(?m)^RUNBOX_DOCKER_SOCKET=npipe:////\./pipe/docker_engine\s*$") {
          $curEnvRaw = $curEnvRaw -replace "(?m)^RUNBOX_DOCKER_SOCKET=npipe:////\./pipe/docker_engine\s*$", "RUNBOX_DOCKER_SOCKET=npipe:////./pipe/dockerDesktopLinuxEngine"
          Set-Content -Path $EnvFile -Value $curEnvRaw -Encoding UTF8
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
      Sync-CallerSessionPath
    } finally {
      Remove-Item -Recurse -Force $TempDir -ErrorAction SilentlyContinue
    }
  }

  # Seamless upgrade flow when an existing installation was detected.
  if ($IsUpgrade -and (-not $ExplicitConfig) -and (-not $Reconfigure)) {
    if ($ReadyDockerPipe -or (Test-DockerEngineReady)) {
      $envLines = Get-Content $EnvFile -ErrorAction SilentlyContinue
      $rawImgLine = ""
      if ($null -ne $envLines) {
        $rawImgLine = [string]($envLines | Where-Object { $_ -match "^RUNBOX_POOL_IMAGE=" } | Select-Object -First 1)
      }
      $curImg = Safe-Trim ($rawImgLine -replace "^RUNBOX_POOL_IMAGE=", "")
      if ($curImg -eq "") {
        Invoke-RunboxCommand pull full --env-file $EnvFile
      } elseif ($curImg -like "xy200303/runbox:v*-minimal") {
        Invoke-RunboxCommand pull minimal --save --env-file $EnvFile
      } elseif ($curImg -like "xy200303/runbox:v*-toolbox") {
        Invoke-RunboxCommand pull toolbox --save --env-file $EnvFile
      } elseif ($curImg -like "xy200303/runbox:v*") {
        Invoke-RunboxCommand pull full --save --env-file $EnvFile
      }
    }
    Invoke-RunboxCommand restart --env-file $EnvFile
    Write-Ok (Format-Msg "upgDone" @($InstalledVer, $Tag))
    & $RunboxExe status --env-file $EnvFile
    Complete-AndExit 0
  }

  $SetupArgs = @("--env-file", $EnvFile) + $PortArgs
  if ($Lang)        { $SetupArgs += @("--lang", $Lang) }
  if ($ChinaMirror) { $SetupArgs += "--china-mirror" }

  if ($UseWizard) {
    Invoke-RunboxCommand setup @SetupArgs
    & $RunboxExe doctor --env-file $EnvFile
    Complete-AndExit 0
  }

  if ($ReadyDockerPipe -or (Test-DockerEngineReady)) {
    $pullTier = if ($Image) { $Image } else { "full" }
    Invoke-RunboxCommand pull $pullTier --save --env-file $EnvFile
  }

  $AllowArgs = if ($AllowHttp) { @("--allow-http") } else { @() }
  if ($Role -eq "worker" -or ($Controller -and $JoinToken -and $Advertise)) {
    Invoke-RunboxCommand join $Controller --token $JoinToken --advertise $Advertise --env-file $EnvFile @PortArgs @AllowArgs --restart
  } elseif ($Role -eq "primary" -or ($Role -ne "worker" -and $Advertise)) {
    Invoke-RunboxCommand cluster init --advertise $Advertise --env-file $EnvFile @PortArgs @AllowArgs --restart
  } else {
    Invoke-RunboxCommand mode server --env-file $EnvFile @PortArgs --restart
  }
  & $RunboxExe doctor --env-file $EnvFile
  Complete-AndExit 0
} catch {
  $errMsg = if ($_.Exception -and $_.Exception.Message) { $_.Exception.Message } else { "$_" }
  $posMsg = if ($_.InvocationInfo -and $_.InvocationInfo.PositionMessage) { "`n" + $_.InvocationInfo.PositionMessage } else { "" }
  Write-Host ("`n  " + $Script:ErrGlyph + " " + (Format-Msg "errPrefix" @($errMsg)) + $posMsg) -ForegroundColor Red
  Complete-AndExit 1
}
