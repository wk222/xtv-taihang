<#
.SYNOPSIS
  构建 Windows 桌面版（Wails v3，无 CGO，不依赖 wails 命令行以外的东西）：前端静态产物 → Windows 资源（图标 / 清单）→ 编译 tabtv.exe。

.DESCRIPTION
  1. `pnpm generate` → frontend\.output\public（-SkipWeb 跳过，沿用上一次的产物）；
  2. `wails3 generate syso` → 仓库根的 wails_windows_amd64.syso（编完即删，不进版本库）。
     图标 / 清单 / 版本信息在 build\windows\；清单声明了 Common-Controls v6，关窗口询问的四个自定义按钮靠它；
  3. `go build -tags production -trimpath -ldflags "-H windowsgui ..."` → build\bin\tabtv.exe。
  wails3 命令行取 F:\tabtv_fast\bin\wails3.exe（v3.1.0）；没有就 `GOBIN=F:\tabtv_fast\bin go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`。
  产物只是 exe：内嵌 PG 与 ffmpeg 的位置由环境变量 TABTV_PG_HOME 等决定（发布包由 build\package.sh 组装）。

.EXAMPLE
  pwsh -File taihang\scripts\build_desktop.ps1 -SkipWeb
#>
param(
  [string]$Wails3 = 'F:\tabtv_fast\bin\wails3.exe',
  [string]$Out = 'build\bin\tabtv.exe',
  [switch]$SkipWeb
)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
Set-Location $repo
function Step($t) { Write-Output ("[{0:HH:mm:ss}] {1}" -f (Get-Date), $t) }

if (-not (Test-Path $Wails3)) { throw "找不到 $Wails3（见脚本头部说明）" }
if (-not $env:TEMP -or $env:TEMP -like 'C:*') { $env:TEMP = 'D:\tabtv\tmp'; $env:TMP = 'D:\tabtv\tmp' }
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
  Step '编译 tabtv.exe'
  $ver = (git describe --tags --always 2>$null); if (-not $ver) { $ver = 'dev' }
  $commit = (git rev-parse --short HEAD 2>$null)
  $now = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')
  $pkg = 'github.com/li904338203/tabtv/backend/internal/platform/buildinfo'
  $ld = "-H windowsgui -s -w -X $pkg.Version=$ver -X $pkg.Commit=$commit -X $pkg.BuildTime=$now"
  New-Item -ItemType Directory -Force (Split-Path $Out) | Out-Null
  $env:CGO_ENABLED = '0'
  go build -tags production -trimpath -ldflags $ld -o $Out .
  if ($LASTEXITCODE -ne 0) { throw 'go build 失败' }
} finally {
  Remove-Item $syso -ErrorAction SilentlyContinue
}
$f = Get-Item $Out
Step ("完成：{0}（{1:N1} MB）" -f $f.FullName, ($f.Length / 1MB))
