# Perohub CLI 远端一键安装脚本（Windows PowerShell）
# 支持直接通过 `irm https://raw.githubusercontent.com/peroperogames/perohub-cli/main/scripts/install-remote.ps1 | iex` 执行。
#
# 可选环境变量 / 参数：
#   PEROHUB_CLI_VERSION / -Version       指定版本标签（如 v0.1.2）；留空自动拉取最新版
#   PEROHUB_CLI_BASE_URL / -BaseUrl      自定义镜像/CDN 基地址（如阿里云 OSS/CDN，末尾不含 /）
#   PEROHUB_CLI_REPO / -Repo             GitHub 仓库（默认 peroperogames/perohub-cli）
#   PEROHUB_INSTALL_DIR / -InstallDir    目标安装目录（默认 %LOCALAPPDATA%\perohub-cli）
#   PEROHUB_CLI_FORCE / -Force           强制重装
#   PEROHUB_SKIP_SKILLS / -SkipSkills    跳过 skills sync

param(
  [string]$Version = $(if ($env:PEROHUB_CLI_VERSION) { $env:PEROHUB_CLI_VERSION } else { "" }),
  [string]$BaseUrl = $(if ($env:PEROHUB_CLI_BASE_URL) { $env:PEROHUB_CLI_BASE_URL } else { "" }),
  [string]$Repo = $(if ($env:PEROHUB_CLI_REPO) { $env:PEROHUB_CLI_REPO } else { "peroperogames/perohub-cli" }),
  [string]$InstallDir = $(if ($env:PEROHUB_INSTALL_DIR) { $env:PEROHUB_INSTALL_DIR } else { "$env:LOCALAPPDATA\perohub-cli" }),
  [switch]$Force = ($env:PEROHUB_CLI_FORCE -eq "1"),
  [switch]$SkipSkills = ($env:PEROHUB_SKIP_SKILLS -eq "1")
)

$ErrorActionPreference = "Stop"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

function Resolve-LatestTag {
  param([string]$RepoName, [string]$MirrorBase)
  $Tag = ""
  if (-not [string]::IsNullOrWhiteSpace($MirrorBase)) {
    $Tag = (Invoke-RestMethod -Uri "$($MirrorBase.TrimEnd('/'))/latest.txt").ToString().Trim()
  } else {
    try {
      $LatestUrl = "https://github.com/$RepoName/releases/latest"
      $Req = [System.Net.HttpWebRequest]::Create($LatestUrl)
      $Req.AllowAutoRedirect = $false
      $Req.UserAgent = "perohub-cli-installer"
      try {
        $Resp = $Req.GetResponse()
      } catch [System.Net.WebException] {
        $Resp = $_.Exception.Response
      }
      if ($null -ne $Resp -and $Resp.Headers["Location"]) {
        $Loc = $Resp.Headers["Location"]
        $Tag = ($Loc.TrimEnd('/') -split '/')[-1]
      }
      if ($null -ne $Resp) { $Resp.Close() }
    } catch {
      $Tag = ""
    }
    if ([string]::IsNullOrWhiteSpace($Tag)) {
      $ApiResp = Invoke-RestMethod -Uri "https://api.github.com/repos/$RepoName/releases/latest" -Headers @{ "User-Agent" = "perohub-cli-installer" }
      $Tag = $ApiResp.tag_name
    }
  }
  if ($Tag -notmatch '^v[0-9]+\.[0-9]+\.[0-9]+([-.][0-9A-Za-z.]+)?$') {
    throw "无法解析有效发布版本标签（得到: $Tag）"
  }
  return $Tag
}

$CleanBase = $BaseUrl.TrimEnd('/')
if ([string]::IsNullOrWhiteSpace($Version)) {
  $Tag = Resolve-LatestTag -RepoName $Repo -MirrorBase $CleanBase
} else {
  $Tag = if ($Version.StartsWith("v")) { $Version } else { "v$Version" }
}
$PlainVersion = $Tag.TrimStart('v')
$TargetPath = Join-Path $InstallDir "perohub-cli.exe"

if ((-not $Force) -and (Test-Path $TargetPath)) {
  $CurrentVer = (& $TargetPath --version 2>$null) -join ""
  if ($CurrentVer.Trim() -eq "perohub-cli version $PlainVersion") {
    Write-Host "已安装最新 Perohub CLI（$($CurrentVer.Trim())，路径: $TargetPath），跳过重复下载。"
    if (-not $SkipSkills) {
      & $TargetPath skills sync
    }
    Write-Host "完成！运行 'perohub-cli auth login'（终端交互）或 'perohub-cli auth login --no-wait'（AI Agent 两步授权）开始使用。"
    return
  }
}

$ArchiveName = "perohub-cli-$Tag-windows-amd64.zip"
$DownloadBase = if ([string]::IsNullOrWhiteSpace($CleanBase)) {
  "https://github.com/$Repo/releases/download/$Tag"
} else {
  "$CleanBase/releases/$Tag"
}

$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("perohub-cli-install-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null

try {
  $ArchivePath = Join-Path $TmpDir $ArchiveName
  $SumsPath = Join-Path $TmpDir "SHA256SUMS.txt"

  Write-Host "正在下载 Perohub CLI $Tag（windows/amd64）..."
  Invoke-WebRequest -UseBasicParsing -Uri "$DownloadBase/$ArchiveName" -OutFile $ArchivePath
  Invoke-WebRequest -UseBasicParsing -Uri "$DownloadBase/SHA256SUMS.txt" -OutFile $SumsPath

  $ExpectedSha = ""
  foreach ($Line in Get-Content $SumsPath) {
    if ($Line -match '^\s*([0-9a-fA-F]{64})\s+\*?(.+?)\s*$') {
      if ($Matches[2] -eq $ArchiveName) {
        $ExpectedSha = $Matches[1].ToLowerInvariant()
        break
      }
    }
  }
  if ([string]::IsNullOrWhiteSpace($ExpectedSha)) {
    throw "SHA256SUMS.txt 中未找到 $ArchiveName 的有效校验值。"
  }

  $ActualSha = (Get-FileHash -Algorithm SHA256 -Path $ArchivePath).Hash.ToLowerInvariant()
  if ($ActualSha -ne $ExpectedSha) {
    throw "安装包 SHA-256 校验失败！预期: $ExpectedSha，实际: $ActualSha"
  }
  Write-Host "SHA-256 校验通过（$($ActualSha.Substring(0, 12))...）。"

  $ExtractDir = Join-Path $TmpDir "extracted"
  Expand-Archive -Path $ArchivePath -DestinationPath $ExtractDir -Force
  $ExtractedBin = Join-Path $ExtractDir "perohub-cli-$Tag-windows-amd64\perohub-cli.exe"
  if (-not (Test-Path $ExtractedBin)) {
    throw "解压后未找到二进制文件: $ExtractedBin"
  }

  New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
  Copy-Item -Force $ExtractedBin $TargetPath
  Write-Host "已安装 perohub-cli.exe 到 $TargetPath"
  & $TargetPath --version

  $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
  $PathEntries = @()
  if (-not [string]::IsNullOrWhiteSpace($UserPath)) {
    $PathEntries = $UserPath -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) }
  }
  if ($PathEntries -notcontains $InstallDir) {
    $NewPath = if ([string]::IsNullOrWhiteSpace($UserPath)) { $InstallDir } else { "$UserPath;$InstallDir" }
    [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
    Write-Host "已将 $InstallDir 添加到当前用户 PATH（重新打开终端后生效）"
  }
  if (($env:Path -split ';') -notcontains $InstallDir) {
    $env:Path = "$InstallDir;$env:Path"
  }

  if (-not $SkipSkills) {
    & $TargetPath skills sync
  }

  Write-Host "完成！运行 'perohub-cli auth login'（终端交互）或 'perohub-cli auth login --no-wait'（AI Agent 两步授权）开始使用。"
} finally {
  if (Test-Path $TmpDir) {
    Remove-Item -Recurse -Force $TmpDir
  }
}
