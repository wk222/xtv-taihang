<#
.SYNOPSIS
  构建 Windows 桌面版（Wails v3，无 CGO，不依赖 wails 命令行以外的东西）：前端静态产物 → Windows 资源（图标 / 清单）→ 编译 xtv.exe。

.DESCRIPTION
  1. `pnpm generate` → frontend\.output\public（-SkipWeb 跳过，沿用上一次的产物）；
  2. `wails3 generate syso` → 仓库根的 wails_windows_amd64.syso（编完即删，不进版本库）。
     图标 / 清单 / 版本信息在 build\windows\；清单声明了 Common-Controls v6，关窗口询问的四个自定义按钮靠它；
  3. `go build -tags $Tags（默认 production；探针构建传 'production probe'）-trimpath -ldflags "-H windowsgui ..."` → build\bin\xtv.exe。
  wails3 命令行按 `-Wails3` / `XTV_WAILS3` 指定；未指定时安装固定版本 v3.1.0 到 `build\bin\tools\`（已在既有构建产物忽略规则内）。
  `XTV_BUILD_TEMP` 可指定高速临时目录；`Version` / `Commit` / `BuildTime` 可由发布流水线显式注入。
  产物只是 exe：内嵌 PG 与 ffmpeg 的位置由环境变量 XTV_PG_HOME 等决定（发布包由 build\package.sh 组装）。

.EXAMPLE
  pwsh -File taihang\scripts\build_desktop.ps1 -SkipWeb
#>
param(
  [string]$Wails3 = '',
  [string]$Out = 'build\bin\xtv.exe',
  [string]$Version = '',
  [string]$Commit = '',
  [string]$BuildTime = '',
  [string]$Tags = 'production',
  [switch]$SkipWeb
)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
Set-Location $repo
function Step($t) { Write-Output ("[{0:HH:mm:ss}] {1}" -f (Get-Date), $t) }

if (-not $Wails3 -and $env:XTV_WAILS3) { $Wails3 = $env:XTV_WAILS3 }
if (-not $Wails3) {
  $toolDir = if ($env:XTV_TOOL_DIR) { $env:XTV_TOOL_DIR } else { Join-Path $repo 'build\bin\tools' }
  $Wails3 = Join-Path $toolDir 'wails3.exe'
  if (-not (Test-Path $Wails3)) {
    Step '安装 wails3 v3.1.0（本仓库构建工具，不进版本库）'
    New-Item -ItemType Directory -Force $toolDir | Out-Null
    $env:GOBIN = (Resolve-Path $toolDir).Path
    go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
    if ($LASTEXITCODE -ne 0) { throw 'go install wails3 失败' }
  }
}
if (-not (Test-Path $Wails3)) { throw "找不到 $Wails3（可用 -Wails3 或 XTV_WAILS3 指定）" }
if ($env:XTV_BUILD_TEMP) {
  New-Item -ItemType Directory -Force $env:XTV_BUILD_TEMP | Out-Null
  $env:TEMP = $env:XTV_BUILD_TEMP; $env:TMP = $env:XTV_BUILD_TEMP
}
$env:NUXT_TELEMETRY_DISABLED = '1'

if (-not $SkipWeb) {
  Step '前端：pnpm generate'
  Push-Location frontend
  try {
    $t0 = Get-Date
    pnpm generate 2>&1 | Select-Object -Last 6
    if ($LASTEXITCODE -ne 0) { throw 'pnpm generate 失败' }
    Step ("前端产物完成，{0:N0} 秒" -f ((Get-Date) - $t0).TotalSeconds)
  } finally { Pop-Location }
}
if (-not (Test-Path 'frontend\.output\public\index.html')) { throw '缺少 frontend\.output\public\index.html，先去掉 -SkipWeb 生成前端' }

Step 'Windows 资源（图标 / 清单 / 版本信息）'
$syso = Join-Path $repo 'wails_windows_amd64.syso'
& $Wails3 generate syso -arch amd64 -icon build\windows\appicon.ico -manifest build\windows\wails.exe.manifest -info build\windows\info.json -out $syso
if ($LASTEXITCODE -ne 0 -or -not (Test-Path $syso)) { throw 'generate syso 失败' }

try {
  Step '编译 xtv.exe'
  if (-not $Version) { $Version = (git describe --tags --always 2>$null); if (-not $Version) { $Version = 'dev' } }
  if (-not $Commit) { $Commit = (git rev-parse --short HEAD 2>$null); if (-not $Commit) { $Commit = 'unknown' } }
  if (-not $BuildTime) { $BuildTime = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ') }
  $pkg = 'github.com/li904338203/xtv/backend/internal/platform/buildinfo'
  $ld = "-H windowsgui -s -w -X $pkg.Version=$Version -X $pkg.Commit=$Commit -X $pkg.BuildTime=$BuildTime"
  New-Item -ItemType Directory -Force (Split-Path $Out) | Out-Null
  $env:CGO_ENABLED = '0'
  go build -tags $Tags -trimpath -ldflags $ld -o $Out .
  if ($LASTEXITCODE -ne 0) { throw 'go build 失败' }
} finally {
  Remove-Item $syso -ErrorAction SilentlyContinue
}
$f = Get-Item $Out
Step ("完成：{0}（{1:N1} MB）" -f $f.FullName, ($f.Length / 1MB))
