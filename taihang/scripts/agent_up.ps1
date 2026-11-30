<#
.SYNOPSIS
  起一套「内置智能体真跑」环境：无窗口后端 + 秘书文本模型（设为可作 Agent 推理模型）+ 一个 muse 视频模型（只登记，不起桥，
  闸门拦着不会提交）+ 空项目。不需要 muse2api / AgentGo。

.DESCRIPTION
  前提：secretary-api 在 127.0.0.1:18090（D:\云电脑穿透\secretary-api，`serve --addr 127.0.0.1:18090 --no-login`）。
  密钥运行时才从 `secretary-api list` 取，只送进后端数据库，不写文件、不打印。
  拆除：pwsh -File taihang\scripts\smoke_gate_down.ps1 -Root F:\xtv_fast\agent
  驱动：node taihang/scripts/agent_run.mjs "<要求>"

.EXAMPLE
  pwsh -File taihang\scripts\agent_up.ps1 -FreshData
#>
param(
  [string]$Root = $(if ($env:AGENT_ROOT) { $env:AGENT_ROOT } else { 'F:\xtv_fast\agent' }),
  [string]$Bin = 'D:\xtv\tmp\bin',
  [string]$PgHome = 'D:\xtv\pg',
  [int]$ApiPort = 8180,
  [int]$SecretaryPort = 18090,
  [string]$SecretaryExe = 'D:\云电脑穿透\secretary-api\secretary-api.exe',
  [string]$TextModel = 'qwen/qwen3.7-max',
  [switch]$FreshData,
  [switch]$NoBuild
)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$utf8 = New-Object System.Text.UTF8Encoding $false
function Write-Step($text) { Write-Output ("[{0:HH:mm:ss}] {1}" -f (Get-Date), $text) }
function Test-Port($port) { [bool](Get-NetTCPConnection -State Listen -LocalPort $port -ErrorAction SilentlyContinue) }

if (-not (Test-Port $SecretaryPort)) { throw "secretary-api 没在 127.0.0.1:$SecretaryPort 监听" }
Push-Location (Split-Path $SecretaryExe)
try { $listing = & $SecretaryExe list 2>&1 | Out-String } finally { Pop-Location }
$m = [regex]::Match($listing, '(?m)^main\b[^\r\n]*?api_key=(sk-sec-[A-Za-z0-9_\-]+)')
if (-not $m.Success) { $m = [regex]::Match($listing, 'api_key=(sk-sec-[A-Za-z0-9_\-]+)') }
if (-not $m.Success) { throw '从 secretary-api list 里没取到 api_key' }
$secretaryKey = $m.Groups[1].Value

$downScript = Join-Path $PSScriptRoot 'smoke_gate_down.ps1'
if (Test-Path (Join-Path $Root 'pids.json')) { & $downScript -Root $Root }

if (-not $NoBuild) {
  Write-Step '编译 headless（增量）'
  New-Item -ItemType Directory -Force $Bin | Out-Null
  Push-Location (Join-Path $repo 'backend')
  try {
    go build -o (Join-Path $Bin 'headless.exe') ./cmd/headless
    if ($LASTEXITCODE -ne 0) { throw 'headless 编译失败' }
  } finally { Pop-Location }
}

if ($FreshData -and (Test-Path (Join-Path $Root 'data'))) { Remove-Item -Recurse -Force (Join-Path $Root 'data') }
New-Item -ItemType Directory -Force (Join-Path $Root 'data') | Out-Null
if (-not $env:TEMP -or $env:TEMP -like 'C:*') { $env:TEMP = 'D:\xtv\tmp'; $env:TMP = 'D:\xtv\tmp' }
$env:XTV_DATA_DIR = Join-Path $Root 'data'
$env:XTV_PG_HOME = $PgHome
$env:SEEAITV_DEV_ALLOW_PRIVATE_NETWORK = 'true'

$out = Join-Path $Root 'headless.log'; $err = Join-Path $Root 'headless.err.log'
$inner = '"{0}" -addr 127.0.0.1:{1} > "{2}" 2> "{3}"' -f (Join-Path $Bin 'headless.exe'), $ApiPort, $out, $err
Write-Step '启动无窗口后端（内嵌 PG 首次启动要 30~60 秒）'
$proc = Start-Process -FilePath 'cmd.exe' -ArgumentList ('/d /s /c "{0}"' -f $inner) -WorkingDirectory $Root -PassThru -WindowStyle Hidden
(@{ headless = $proc.Id } | ConvertTo-Json) | Set-Content -Path (Join-Path $Root 'pids.json') -Encoding utf8

$deadline = (Get-Date).AddSeconds(240); $ready = $false
while ((Get-Date) -lt $deadline) {
  try { Invoke-WebRequest -Uri "http://127.0.0.1:$ApiPort/api/v1/gate/config" -UseBasicParsing -TimeoutSec 3 | Out-Null; $ready = $true; break } catch { Start-Sleep -Milliseconds 700 }
  if ($proc.HasExited) { throw ("后端已退出：" + ((Get-Content $err -Tail 8 -ErrorAction SilentlyContinue) -join "`n")) }
}
if (-not $ready) { throw '后端 240 秒内没有就绪' }

function Api($method, $path, $body) {
  $uri = "http://127.0.0.1:$ApiPort$path"
  if ($null -eq $body) { return Invoke-RestMethod -Method $method -Uri $uri }
  $json = $body | ConvertTo-Json -Depth 20 -Compress
  return Invoke-RestMethod -Method $method -Uri $uri -ContentType 'application/json; charset=utf-8' -Body ($utf8.GetBytes($json))
}
function Provider($code, $name, $baseUrl, $key, $concurrent, $timeoutMs) {
  $null = Api PUT '/api/v1/admin/models/providers' @{
    code = $code; name = $name; adapterType = 'configurable_http'; baseUrl = $baseUrl
    authType = 'bearer'; apiKey = @{ action = 'replace'; value = $key }
    connectTimeoutMs = 5000; requestTimeoutMs = $timeoutMs; idleTimeoutMs = $timeoutMs; maxRetries = 0; maxConcurrent = $concurrent; status = 'enabled'
  }
}
function Model($def) {
  $null = Api PUT '/api/v1/admin/models/' ($def + @{ status = 'disabled' })
  $null = Api POST "/api/v1/admin/model-templates/recommend-bindings/$($def.code)" $null
  $null = Api PUT '/api/v1/admin/models/' ($def + @{ status = 'enabled' })
}

Write-Step "写种子：秘书文本模型 $TextModel（可作 Agent 推理模型）"
Provider 'secretary' '云电脑秘书（文本）' "http://127.0.0.1:$SecretaryPort/v1" $secretaryKey 2 180000
Model @{
  code = 'agent_qwen'; name = '智能体（千问）'; providerCode = 'secretary'; domain = 'text'; upstreamModelCode = $TextModel
  apiProtocol = 'openai_chat'; submitPath = '/chat/completions'; estSeconds = 30; sort = 1; agentCapable = $true
}
Write-Step '写种子：DeepSeek V4 Flash（同一个秘书通道，对比用；会话里用 prefs.reasoning.model 选）'
Model @{
  code = 'agent_deepseek'; name = '智能体（DeepSeek V4 Flash）'; providerCode = 'secretary'; domain = 'text'; upstreamModelCode = 'deepseek-v4-flash'
  apiProtocol = 'openai_chat'; submitPath = '/chat/completions'; estSeconds = 30; sort = 3; agentCapable = $true
}
Write-Step '写种子：muse 视频模型（只登记；没起桥，闸门拦着不会提交）'
Provider 'muse' 'Muse（仅登记）' 'http://127.0.0.1:18611' 'local-bridge' 1 120000
Model @{
  code = 'muse_video'; name = 'Muse 视频（免费，单条最长 10 秒）'; providerCode = 'muse'; domain = 'video'; upstreamModelCode = 'muse-video'
  apiProtocol = 'muse_video'; submitPath = '/v1/videos'; queryPath = '/v1/videos/{taskId}'; estSeconds = 120; sort = 2; maxDurationSec = 10
}
$null = Api PUT '/api/v1/settings' @{ 'provider.allow_private_network' = $true }

$project = Api POST '/api/v1/projects' @{ name = '智能体真跑' }
$info = [ordered]@{ root = $Root; projectId = [string]$project.id; api = "http://127.0.0.1:$ApiPort" }
[System.IO.File]::WriteAllText((Join-Path $Root 'agent.json'), ($info | ConvertTo-Json), $utf8)
Write-Step '就绪'
$info | ConvertTo-Json
