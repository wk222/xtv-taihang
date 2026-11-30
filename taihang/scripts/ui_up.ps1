<#
.SYNOPSIS
  在「已有数据」上起后端 + nuxt dev，打开浏览器看画布（不写种子、不删数据）。

.DESCRIPTION
  数据目录默认 F:\xtv_fast\agent\data（agent_up.ps1 / agent_run.mjs 真跑留下的项目与画布）。
  后端 127.0.0.1:8180，前端 127.0.0.1:3000（/api 代理到 8180）。
  拆除：pwsh -File taihang\scripts\smoke_gate_down.ps1 -Root F:\xtv_fast\agent
  ⚠️ 不会设置模型密钥：只能看画布与文档，智能体对话 / 生成需要先用 agent_up.ps1 重新播种。
#>
param(
  [string]$Root = 'F:\xtv_fast\agent',
  [string]$Bin = 'D:\xtv\tmp\bin',
  [string]$PgHome = 'D:\xtv\pg',
  [int]$ApiPort = 8180,
  [int]$WebPort = 3000,
  [switch]$NoBuild
)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
function Write-Step($text) { Write-Output ("[{0:HH:mm:ss}] {1}" -f (Get-Date), $text) }
function Wait-Http($url, $sec, $proc) {
  $deadline = (Get-Date).AddSeconds($sec)
  while ((Get-Date) -lt $deadline) {
    try { Invoke-WebRequest -Uri $url -UseBasicParsing -TimeoutSec 3 | Out-Null; return } catch { Start-Sleep -Milliseconds 800 }
    if ($proc.HasExited) { throw "进程已退出，看 $Root 下的 *.err.log" }
  }
  throw "$url 在 $sec 秒内没有就绪"
}

& (Join-Path $PSScriptRoot 'smoke_gate_down.ps1') -Root $Root | Out-Null
if (-not (Test-Path (Join-Path $Root 'data'))) { throw "没有数据目录 $Root\data，先跑 agent_up.ps1" }

if (-not $NoBuild) {
  Write-Step '编译 headless（增量）'
  New-Item -ItemType Directory -Force $Bin | Out-Null
  Push-Location (Join-Path $repo 'backend')
  try { go build -o (Join-Path $Bin 'headless.exe') ./cmd/headless; if ($LASTEXITCODE -ne 0) { throw 'headless 编译失败' } } finally { Pop-Location }
}

if (-not $env:TEMP -or $env:TEMP -like 'C:*') { $env:TEMP = 'D:\xtv\tmp'; $env:TMP = 'D:\xtv\tmp' }
$env:XTV_DATA_DIR = Join-Path $Root 'data'
$env:XTV_PG_HOME = $PgHome
$env:SEEAITV_DEV_ALLOW_PRIVATE_NETWORK = 'true'
$env:NUXT_TELEMETRY_DISABLED = '1'

$pids = @{}
function Start-Bg($name, $exe, $argList, $workDir) {
  $out = Join-Path $Root "$name.log"; $err = Join-Path $Root "$name.err.log"
  $e = if ($exe -match '[\\/ ]') { '"' + $exe + '"' } else { $exe }
  $inner = '{0} {1} > "{2}" 2> "{3}"' -f $e, ($argList -join ' '), $out, $err
  $p = Start-Process -FilePath 'cmd.exe' -ArgumentList ('/d /s /c "{0}"' -f $inner) -WorkingDirectory $workDir -PassThru -WindowStyle Hidden
  $script:pids[$name] = $p.Id
  ($script:pids | ConvertTo-Json) | Set-Content -Path (Join-Path $Root 'pids.json') -Encoding utf8
  return $p
}

Write-Step '启动后端（内嵌 PG 要 30~60 秒）'
$api = Start-Bg 'headless' (Join-Path $Bin 'headless.exe') @('-addr', "127.0.0.1:$ApiPort") $Root
Wait-Http "http://127.0.0.1:$ApiPort/api/v1/gate/config" 240 $api

Write-Step "启动 nuxt dev（127.0.0.1:$WebPort；首次编译 30~90 秒）"
$web = Start-Bg 'nuxt' 'pnpm' @('exec', 'nuxt', 'dev', '--host', '127.0.0.1', '--port', "$WebPort") (Join-Path $repo 'frontend')
Wait-Http "http://127.0.0.1:$WebPort/" 300 $web

$projects = (Invoke-RestMethod "http://127.0.0.1:$ApiPort/api/v1/projects")
$list = if ($projects.items) { $projects.items } else { $projects }
Write-Step '就绪。项目：'
foreach ($p in @($list)) { Write-Output ("  {0}  {1}  http://127.0.0.1:{2}/video/canvas/{0}" -f $p.id, $p.name, $WebPort) }
