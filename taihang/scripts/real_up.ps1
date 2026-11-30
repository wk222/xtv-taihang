<#
.SYNOPSIS
  起一套「真跑」环境：真实的评审会文本模型（云电脑秘书 secretary-api）+ 真实的视频通道（muse2api，经 musebridge 转成 openai_video 协议）
  + 无窗口后端 + 种子项目与画布（+ 可选 Nuxt）。与 smoke_gate_up.ps1 的区别：这里没有任何假上游。

.DESCRIPTION
  前提（本脚本不替你起，起不来会明说）：
    - muse2api 在 127.0.0.1:18610，账号已登录（D:\AI短剧\.cache\start_muse2api.py 能起）；
    - secretary-api 在 127.0.0.1:18090（D:\云电脑穿透\secretary-api，`serve --addr 127.0.0.1:18090 --no-login`）。
  本脚本：编译 → 起 musebridge（18611）→ 起无窗口后端（8190）→ 写种子 → 写 <Root>\real.json。
  文本模型的密钥运行时才从 `secretary-api list` 里取，只送进后端的数据库，不写文件、不打印。
  拆除：pwsh -File taihang\scripts\smoke_gate_down.ps1 -Root <Root>（它按 pids.json 杀进程，与环境无关）。

.EXAMPLE
  pwsh -File taihang\scripts\real_up.ps1 -FreshData
#>
param(
  [string]$Root = $(if ($env:REAL_ROOT) { $env:REAL_ROOT } else { 'F:\tabtv_fast\real' }),
  [string]$Bin = 'D:\tabtv\tmp\bin',
  [string]$PgHome = 'D:\tabtv\pg',
  [int]$ApiPort = 8180,   # nuxt dev 的 /api 代理写死指向 8180（nuxt.config.ts），要看界面就别改
  [int]$BridgePort = 18611,
  [int]$MusePort = 18610,
  [int]$SecretaryPort = 18090,
  [string]$SecretaryExe = 'D:\云电脑穿透\secretary-api\secretary-api.exe',
  [string]$TextModel = 'qwen/qwen3.7-max',
  [int]$WebPort = 3000,
  [string]$AgentGoInfo = 'F:\tabtv_fast\agentgo_data\agentgo-serve.json',   # AgentGo --serve 写的连接信息（含令牌），数据目录见 real_deps.ps1
  [switch]$Nuxt,
  [switch]$FreshData,
  [switch]$NoBuild
)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$utf8 = New-Object System.Text.UTF8Encoding $false
function Write-Step($text) { Write-Output ("[{0:HH:mm:ss}] {1}" -f (Get-Date), $text) }
function Test-Port($port) { [bool](Get-NetTCPConnection -State Listen -LocalPort $port -ErrorAction SilentlyContinue) }

if (-not (Test-Port $MusePort)) { throw "muse2api 没在 127.0.0.1:$MusePort 监听：先 python D:\AI短剧\.cache\start_muse2api.py（账号要已登录）" }
if (-not (Test-Port $SecretaryPort)) { throw "secretary-api 没在 127.0.0.1:$SecretaryPort 监听：先在 D:\云电脑穿透\secretary-api 里 serve --addr 127.0.0.1:$SecretaryPort --no-login" }

# 文本模型的密钥：运行时取，不落盘
Push-Location (Split-Path $SecretaryExe)   # list 从当前目录读 accounts.json
try { $listing = & $SecretaryExe list 2>&1 | Out-String } finally { Pop-Location }
$m = [regex]::Match($listing, '(?m)^main\b[^\r\n]*?api_key=(sk-sec-[A-Za-z0-9_\-]+)')
if (-not $m.Success) { $m = [regex]::Match($listing, 'api_key=(sk-sec-[A-Za-z0-9_\-]+)') }
if (-not $m.Success) { throw '从 secretary-api list 里没取到 api_key' }
$secretaryKey = $m.Groups[1].Value

$downScript = Join-Path $PSScriptRoot 'smoke_gate_down.ps1'
if (Test-Path (Join-Path $Root 'pids.json')) { & $downScript -Root $Root }

if (-not $NoBuild) {
  Write-Step '编译 headless 与 musebridge（增量）'
  New-Item -ItemType Directory -Force $Bin | Out-Null
  Push-Location (Join-Path $repo 'backend')
  try {
    go build -o (Join-Path $Bin 'headless.exe') ./cmd/headless
    if ($LASTEXITCODE -ne 0) { throw 'headless 编译失败' }
    go build -o (Join-Path $Bin 'musebridge.exe') ./cmd/musebridge
    if ($LASTEXITCODE -ne 0) { throw 'musebridge 编译失败' }
  } finally { Pop-Location }
}

if ($FreshData -and (Test-Path (Join-Path $Root 'data'))) { Remove-Item -Recurse -Force (Join-Path $Root 'data') }
New-Item -ItemType Directory -Force (Join-Path $Root 'data') | Out-Null
if (-not $env:TEMP -or $env:TEMP -like 'C:*') { $env:TEMP = 'D:\tabtv\tmp'; $env:TMP = 'D:\tabtv\tmp' }
$env:TABTV_DATA_DIR = Join-Path $Root 'data'
$env:TABTV_PG_HOME = $PgHome
$env:SEEAITV_DEV_ALLOW_PRIVATE_NETWORK = 'true'   # muse2api、secretary-api、musebridge 都在回环地址
$env:NUXT_TELEMETRY_DISABLED = '1'

$pids = [ordered]@{}
# 用 cmd 做重定向，原因见 smoke_gate_up.ps1（Start-Process -Redirect* 会把管道写端漏给长期子进程）
function Start-Bg($name, $file, $argList, $workDir) {
  $out = Join-Path $Root "$name.log"
  $err = Join-Path $Root "$name.err.log"
  $exe = if ($file -match '[\\/ ]') { '"' + $file + '"' } else { $file }
  $inner = '{0} {1} > "{2}" 2> "{3}"' -f $exe, ($argList -join ' '), $out, $err
  $p = Start-Process -FilePath 'cmd.exe' -ArgumentList ('/d /s /c "{0}"' -f $inner) -WorkingDirectory $workDir -PassThru -WindowStyle Hidden
  $p | Add-Member -NotePropertyName ErrLog -NotePropertyValue $err -Force
  $script:pids[$name] = $p.Id
  ($script:pids | ConvertTo-Json) | Set-Content -Path (Join-Path $Root 'pids.json') -Encoding utf8
  return $p
}
function Wait-Http($url, $seconds, $what, $proc) {
  $deadline = (Get-Date).AddSeconds($seconds)
  while ((Get-Date) -lt $deadline) {
    try { Invoke-WebRequest -Uri $url -UseBasicParsing -TimeoutSec 3 | Out-Null; return } catch { Start-Sleep -Milliseconds 700 }
    if ($proc -and $proc.HasExited) {
      $tail = if ($proc.ErrLog -and (Test-Path $proc.ErrLog)) { (Get-Content $proc.ErrLog -Tail 8 -ErrorAction SilentlyContinue) -join "`n" } else { '' }
      throw "$what 的进程已退出（退出码 $($proc.ExitCode))。日志尾部：`n$tail"
    }
  }
  throw "$what 在 $seconds 秒内没有就绪：$url"
}
function Api($method, $path, $body) {
  $uri = "http://127.0.0.1:$ApiPort$path"
  if ($null -eq $body) { return Invoke-RestMethod -Method $method -Uri $uri }
  $json = $body | ConvertTo-Json -Depth 20 -Compress
  return Invoke-RestMethod -Method $method -Uri $uri -ContentType 'application/json; charset=utf-8' -Body ($utf8.GetBytes($json))
}

Write-Step "启动 musebridge（127.0.0.1:$BridgePort → muse2api :$MusePort）"
$procBridge = Start-Bg 'musebridge' (Join-Path $Bin 'musebridge.exe') @('-listen', "127.0.0.1:$BridgePort", '-upstream', "http://127.0.0.1:$MusePort") $Root
Wait-Http "http://127.0.0.1:$BridgePort/v1/models" 30 'musebridge' $procBridge

Write-Step '启动无窗口后端（内嵌 PG 首次启动要 30~60 秒）'
$procApi = Start-Bg 'headless' (Join-Path $Bin 'headless.exe') @('-addr', "127.0.0.1:$ApiPort") $Root
Wait-Http "http://127.0.0.1:$ApiPort/api/v1/gate/config" 240 '后端' $procApi

function Provider($code, $name, $baseUrl, $key, $concurrent, $timeoutMs) {
  $null = Api PUT '/api/v1/admin/models/providers' @{
    code = $code; name = $name; adapterType = 'configurable_http'; baseUrl = $baseUrl
    authType = 'bearer'; apiKey = @{ action = 'replace'; value = $key }
    connectTimeoutMs = 5000; requestTimeoutMs = $timeoutMs; idleTimeoutMs = $timeoutMs; maxRetries = 0; maxConcurrent = $concurrent; status = 'enabled'
  }
}
# 模型要先以「停用」建出来、绑上操作，才能启用
function Model($def) {
  $null = Api PUT '/api/v1/admin/models/' ($def + @{ status = 'disabled' })
  $null = Api POST "/api/v1/admin/model-templates/recommend-bindings/$($def.code)" $null
  $null = Api PUT '/api/v1/admin/models/' ($def + @{ status = 'enabled' })
}

Write-Step '写种子：muse 视频通道（一个账号一次只出一条，并发 1）'
Provider 'muse' 'Muse（免费，经 musebridge）' "http://127.0.0.1:$BridgePort" 'local-bridge' 1 120000
Model @{
  code = 'muse_video'; name = 'Muse 视频（免费，单条最长 10 秒）'; providerCode = 'muse'; domain = 'video'; upstreamModelCode = 'muse-video'
  apiProtocol = 'openai_video'; submitPath = '/v1/videos'; queryPath = '/v1/videos/{taskId}'; estSeconds = 120; sort = 1; maxDurationSec = 10
}

Write-Step "写种子：评审会发言模型（云电脑秘书 $TextModel）"
Provider 'secretary' '云电脑秘书（文本）' "http://127.0.0.1:$SecretaryPort/v1" $secretaryKey 2 120000
Model @{
  code = 'council_qwen'; name = '评审会发言（千问）'; providerCode = 'secretary'; domain = 'text'; upstreamModelCode = $TextModel
  apiProtocol = 'openai_chat'; submitPath = '/chat/completions'; estSeconds = 30; sort = 2
}
$null = Api PUT '/api/v1/settings' @{ 'provider.allow_private_network' = $true; 'council.model' = 'council_qwen'; 'council.rounds' = 3 }
if (Test-Path $AgentGoInfo) {
  # AgentGo 常驻网关在跑：把地址与令牌写进设置（令牌只经内存，不打印不落盘）。选谁发言由驱动的 --speaker 决定。
  $ag = Get-Content $AgentGoInfo -Raw | ConvertFrom-Json
  $null = Api PUT '/api/v1/settings' @{ 'council.agentgo_url' = "http://$($ag.addr)"; 'council.agentgo_token' = [string]$ag.token }
  Write-Step "AgentGo 网关已登记：http://$($ag.addr)"
}

Write-Step '写种子：项目与画布（评审会节点 → 视频节点）'
$project = Api POST '/api/v1/projects' @{ name = '太行犬四狗开口（真跑）' }
$projectId = [string]$project.id
$draft = '老卫生室门口，四条太行犬并排蹲坐，中间的黑狗转头看向镜头，嘴巴一张一合像在说话，镜头缓慢推近到黑狗面部特写。竖屏，写实风格，画面里没有人。'
$canvas = @{
  schemaVersion = 1; viewport = @{ x = 0; y = 0; zoom = 1 }
  edges = @(@{ id = 'e_council_video'; source = 'n_council'; sourceHandle = 'out'; target = 'n_video'; targetHandle = 'in'; order = 1 })
  nodes = @(
    @{ id = 'n_council'; type = 'text'; title = '评审会'; position = @{ x = 80; y = 80 }; size = @{ w = 360; h = 260 }; params = @{ model = 'taihang_council'; prompt = $draft } },
    @{ id = 'n_video'; type = 'video'; title = '太行犬开口（10 秒）'; position = @{ x = 580; y = 80 }; size = @{ w = 340; h = 200 }; params = @{ model = 'muse_video'; prompt = ''; aspect_ratio = '9:16'; duration = 10 } }
  )
}
$detail = Api GET "/api/v1/projects/$projectId" $null
$version = if ($null -ne $detail.canvasVersion) { [int]$detail.canvasVersion } elseif ($null -ne $detail.version) { [int]$detail.version } else { 0 }
$null = Api PUT "/api/v1/projects/$projectId/canvas" @{ canvasData = $canvas; version = $version }

if ($Nuxt) {
  Write-Step "启动 nuxt dev（127.0.0.1:$WebPort；首次编译要 30~90 秒）"
  $procWeb = Start-Bg 'nuxt' 'pnpm' @('exec', 'nuxt', 'dev', '--host', '127.0.0.1', '--port', "$WebPort") (Join-Path $repo 'frontend')
  Wait-Http "http://127.0.0.1:$WebPort/" 300 'nuxt dev' $procWeb
}

$info = [ordered]@{
  root = $Root; projectId = $projectId; api = "http://127.0.0.1:$ApiPort"; bridge = "http://127.0.0.1:$BridgePort"
  web = "http://127.0.0.1:$WebPort"; canvasUrl = "http://127.0.0.1:$WebPort/video/canvas/$projectId"; draft = $draft
}
[System.IO.File]::WriteAllText((Join-Path $Root 'real.json'), ($info | ConvertTo-Json), $utf8)
Write-Step '就绪'
$info | ConvertTo-Json
