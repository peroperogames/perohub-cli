# Perohub CLI Windows 一键安装脚本（PowerShell）
param(
  [string]$SourceBinary = "",
  [string]$InstallDir = "$env:LOCALAPPDATA\perohub-cli",
  [switch]$SkipSkills
)

$ErrorActionPreference = "Stop"
$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$RepoRoot = Split-Path -Parent $ScriptDir

if ([string]::IsNullOrWhiteSpace($SourceBinary)) {
  $ReleaseBin = Join-Path $RepoRoot "perohub-cli.exe"
  $LocalBin = Join-Path $RepoRoot "bin\perohub-cli.exe"
  $DistBin = Join-Path $RepoRoot "dist\perohub-cli-windows-amd64.exe"
  if (Test-Path $ReleaseBin) {
    $SourceBinary = $ReleaseBin
  } elseif ((Test-Path $LocalBin) -and (Test-Path $DistBin)) {
    if ((Get-Item $LocalBin).LastWriteTimeUtc -ge (Get-Item $DistBin).LastWriteTimeUtc) {
      $SourceBinary = $LocalBin
    } else {
      $SourceBinary = $DistBin
    }
  } elseif (Test-Path $LocalBin) {
    $SourceBinary = $LocalBin
  } else {
    $SourceBinary = $DistBin
  }
}
if (-not (Test-Path $SourceBinary)) {
  throw "未找到 Windows 二进制文件: $SourceBinary（请先构建或传入 -SourceBinary）"
}

New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
$TargetPath = Join-Path $InstallDir "perohub-cli.exe"
Copy-Item -Force $SourceBinary $TargetPath
Write-Host "已安装 perohub-cli.exe 到 $TargetPath（来源: $SourceBinary）"
& $TargetPath --version

$UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
if ($UserPath -notlike "*$InstallDir*") {
  $NewPath = if ([string]::IsNullOrWhiteSpace($UserPath)) { $InstallDir } else { "$UserPath;$InstallDir" }
  [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
  Write-Host "已将 $InstallDir 添加到当前用户 PATH（重新打开终端后生效）"
}

if (-not $SkipSkills) {
  & $TargetPath skills sync
}

Write-Host "完成！运行 'perohub-cli auth login' 开始使用 Perohub CLI。"
