<#
.SYNOPSIS
  起一套「闸门浏览器冒烟」环境：假上游 + 无窗口后端 + 种子数据（+ 可选 Nuxt 开发服务器）。

.DESCRIPTION
  用于太行二开的浏览器端到端验证（M2 起）。全部进程在后台，日志与 PID 都在 -Root 下；
  脚本自己阻塞等就绪，调用方不要轮询。用完跑 smoke_gate_down.ps1 清理。

  1. fakeupstream（OpenAI Video 兼容假上游，数提交次数：GET /_stats；另有 OpenAI Chat 兼容的评审会发言，剧本见 cmd/fakeupstream/chat.go）
  2. headless（与桌面版同一套启动编排，API 在 127.0.0.1:8180）
  3. 种子：厂商 gatefake + 模型 gate_video（9:16 / 5 秒）+ 闸门单价；厂商 chatfake + 文本模型 council_chat（评审会发言用，
     council.model 指向它）；一个项目与一块画布（含两个视频节点）
  4. -Nuxt：nuxt dev 在 127.0.0.1:3000，/api 代理到 8180

  结果写到 <Root>\smoke.json（项目号、画布地址、各端口）。

.EXAMPLE
  pwsh -File taihang\scripts\smoke_gate_up.ps1 -Nuxt
#>
param(
  [string]$Root = $(if ($env:SMOKE_ROOT) { $env:SMOKE_ROOT } else { 'D:\tabtv\tmp\smoke' }),   # fast_env.ps1 会把它指到 F:
  [string]$Bin = 'D:\tabtv\tmp\bin',
  [string]$PgHome = 'D:\tabtv\pg',
  [int]$FakePort = 18090,
  [int]$ApiPort = 8180,
  [int]$WebPort = 3000,
  [int]$CompleteAfter = 3,
  [int]$ChatDelayMs = 1500,   # 评审会每次发言前等多久：评审会很快就开完，不放慢的话浏览器看不到「评审中」
  [switch]$Nuxt,
  [switch]$FreshData,
  [switch]$NoBuild   # 跳过编译（默认每次都编译，见下）
)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$utf8 = New-Object System.Text.UTF8Encoding $false

function Write-Step($text) { Write-Output ("[{0:HH:mm:ss}] {1}" -f (Get-Date), $text) }

# 已经有一套在跑就先拆掉，避免端口冲突
$downScript = Join-Path $PSScriptRoot 'smoke_gate_down.ps1'
if (Test-Path (Join-Path $Root 'pids.json')) { & $downScript -Root $Root }

# 先编译再起。冒烟环境跑的是预编译的 exe：改了后端不重编译，浏览器验收测的就是旧后端 —— 会「假绿」（M2b 里差点这样）。
# 必须放在上面的拆除之后：Windows 上正在运行的 exe 不能被覆盖。热缓存下增量编译只要 2 秒左右，所以默认总是编译。
if (-not $NoBuild) {
  Write-Step '编译 headless 与 fakeupstream（增量；-NoBuild 跳过）'
  New-Item -ItemType Directory -Force $Bin | Out-Null
  Push-Location (Join-Path $repo 'backend')
  try {
    go build -o (Join-Path $Bin 'headless.exe') ./cmd/headless
    if ($LASTEXITCODE -ne 0) { throw 'headless 编译失败' }
    go build -o (Join-Path $Bin 'fakeupstream.exe') ./cmd/fakeupstream
    if ($LASTEXITCODE -ne 0) { throw 'fakeupstream 编译失败' }
  } finally { Pop-Location }
}

if ($FreshData -and (Test-Path (Join-Path $Root 'data'))) { Remove-Item -Recurse -Force (Join-Path $Root 'data') }
New-Item -ItemType Directory -Force (Join-Path $Root 'data') | Out-Null

if (-not $env:TEMP -or $env:TEMP -like 'C:*') { $env:TEMP = 'D:\tabtv\tmp'; $env:TMP = 'D:\tabtv\tmp' }   # 不放 C 盘；已被 fast_env.ps1 指到 F: 就不动
$env:TABTV_DATA_DIR = Join-Path $Root 'data'
$env:TABTV_PG_HOME = $PgHome
$env:SEEAITV_DEV_ALLOW_PRIVATE_NETWORK = 'true'   # 假上游在回环地址
$env:NUXT_TELEMETRY_DISABLED = '1'

$pids = [ordered]@{}
# 为什么不用 Start-Process -RedirectStandardOutput：它走 CreateProcess(bInheritHandles=true)，会把本脚本的
# 标准输出管道写端漏给长期运行的子进程；脚本被 `| Select-Object` 之类接管道调用时，管道永远等不到 EOF，调用方卡死。
# 改成 cmd 自己做重定向（无重定向参数 ⇒ ShellExecute，不继承句柄）。
function Start-Bg($name, $file, $argList, $workDir) {
  $out = Join-Path $Root "$name.log"
  $err = Join-Path $Root "$name.err.log"
  # ⚠️ 裸命令名（pnpm）不能加引号：cmd 会把 "pnpm" 当路径去找，报「系统找不到指定的路径」，进程立刻退出 ——
  #    第一版统一加了引号，nuxt 起不来，而脚本傻等满 300 秒才报错。带路径的 exe 才需要引号。
  $exe = if ($file -match '[\\/ ]') { '"' + $file + '"' } else { $file }
  $inner = '{0} {1} > "{2}" 2> "{3}"' -f $exe, ($argList -join ' '), $out, $err
  $p = Start-Process -FilePath 'cmd.exe' -ArgumentList ('/d /s /c "{0}"' -f $inner) -WorkingDirectory $workDir `
    -PassThru -WindowStyle Hidden
  $p | Add-Member -NotePropertyName ErrLog -NotePropertyValue $err -Force   # 等就绪时进程若已退出，要把这份日志打出来
  $script:pids[$name] = $p.Id
  ($script:pids | ConvertTo-Json) | Set-Content -Path (Join-Path $Root 'pids.json') -Encoding utf8
  return $p
}

function Wait-Http($url, $seconds, $what, $proc) {
  $deadline = (Get-Date).AddSeconds($seconds)
  while ((Get-Date) -lt $deadline) {
    try { Invoke-WebRequest -Uri $url -UseBasicParsing -TimeoutSec 3 | Out-Null; return } catch { Start-Sleep -Milliseconds 700 }
    # 进程已经退出就立刻报错，别等满超时（那 300 秒是白等的）
    if ($proc -and $proc.HasExited) {
      $tail = if ($proc.ErrLog -and (Test-Path $proc.ErrLog)) { (Get-Content $proc.ErrLog -Tail 8 -ErrorAction SilentlyContinue) -join "`n" } else { '' }
      throw "$what 的进程已退出（退出码 $($proc.ExitCode)），不用再等。日志尾部：`n$tail"
    }
  }
  throw "$what 在 $seconds 秒内没有就绪：$url（看 $Root 下的日志）"
}

function Api($method, $path, $body) {
  $uri = "http://127.0.0.1:$ApiPort$path"
  if ($null -eq $body) { return Invoke-RestMethod -Method $method -Uri $uri }
  $json = $body | ConvertTo-Json -Depth 20 -Compress
  return Invoke-RestMethod -Method $method -Uri $uri -ContentType 'application/json; charset=utf-8' -Body ($utf8.GetBytes($json))
}

Write-Step '启动假上游'
$procFake = Start-Bg 'fake' (Join-Path $Bin 'fakeupstream.exe') @('-addr', "127.0.0.1:$FakePort", '-complete-after', $CompleteAfter, '-chat-delay', "$($ChatDelayMs)ms") $Root
Wait-Http "http://127.0.0.1:$FakePort/_stats" 30 '假上游' $procFake

Write-Step '启动无窗口后端（内嵌 PG 首次启动要 30~60 秒）'
$procApi = Start-Bg 'headless' (Join-Path $Bin 'headless.exe') @('-addr', "127.0.0.1:$ApiPort") $Root
Wait-Http "http://127.0.0.1:$ApiPort/api/v1/gate/config" 240 '后端' $procApi

Write-Step '写种子：厂商 / 模型 / 单价'
$null = Api PUT '/api/v1/admin/models/providers' @{
  code = 'gatefake'; name = '闸门假上游'; adapterType = 'configurable_http'; baseUrl = "http://127.0.0.1:$FakePort"
  authType = 'bearer'; apiKey = @{ action = 'replace'; value = 'sk-smoke-123456' }
  connectTimeoutMs = 5000; requestTimeoutMs = 60000; idleTimeoutMs = 60000; maxRetries = 0; maxConcurrent = 3; status = 'enabled'
}
function VideoModel($status) {
  @{
    code = 'gate_video'; name = '闸门视频'; providerCode = 'gatefake'; domain = 'video'; upstreamModelCode = 'fake-video'
    apiProtocol = 'openai_video'; submitPath = '/v1/videos'; queryPath = '/v1/videos/{taskId}'; estSeconds = 60
    status = $status; sort = 1; maxDurationSec = 12
  }
}
# 模型要先以「停用」建出来、绑上操作，才能启用
$null = Api PUT '/api/v1/admin/models/' (VideoModel 'disabled')
$null = Api POST '/api/v1/admin/model-templates/recommend-bindings/gate_video' $null
$null = Api PUT '/api/v1/admin/models/' (VideoModel 'enabled')
$null = Api PUT '/api/v1/gate/policies/gate_video' @{ fenPerUnit = 6 }

Write-Step '写种子：评审会的发言模型（假文本上游）'
$null = Api PUT '/api/v1/admin/models/providers' @{
  code = 'chatfake'; name = '评审假文本上游'; adapterType = 'configurable_http'; baseUrl = "http://127.0.0.1:$FakePort/v1"
  authType = 'bearer'; apiKey = @{ action = 'replace'; value = 'sk-smoke-123456' }
  connectTimeoutMs = 5000; requestTimeoutMs = 60000; idleTimeoutMs = 60000; maxRetries = 0; maxConcurrent = 3; status = 'enabled'
}
function ChatModel($status) {
  @{
    code = 'council_chat'; name = '评审假文本'; providerCode = 'chatfake'; domain = 'text'; upstreamModelCode = 'fake-chat'
    apiProtocol = 'openai_chat'; submitPath = '/chat/completions'; estSeconds = 30; status = $status; sort = 2
  }
}
$null = Api PUT '/api/v1/admin/models/' (ChatModel 'disabled')
$null = Api POST '/api/v1/admin/model-templates/recommend-bindings/council_chat' $null
$null = Api PUT '/api/v1/admin/models/' (ChatModel 'enabled')
$null = Api PUT '/api/v1/settings' @{ 'provider.allow_private_network' = $true; 'council.model' = 'council_chat'; 'council.rounds' = 3 }

Write-Step '写种子：项目与画布（两个内容相同的视频节点：第二个用来验「同内容撞车」）'
$project = Api POST '/api/v1/projects' @{ name = '闸门冒烟' }
$projectId = [string]$project.id
function VideoNode($id, $title, $x) {
  @{
    id = $id; type = 'video'; title = $title; position = @{ x = $x; y = 120 }; size = @{ w = 330; h = 180 }
    params = @{ model = 'gate_video'; prompt = '四条狗站在老卫生室门口，镜头缓慢推近，不要字幕'; aspect_ratio = '9:16'; duration = 5 }
  }
}
$canvas = @{
  schemaVersion = 1; viewport = @{ x = 0; y = 0; zoom = 1 }; edges = @()
  nodes = @((VideoNode 'n_video_1' '太行犬开口' 120), (VideoNode 'n_video_2' '太行犬开口（副本）' 620))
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
  root = $Root; projectId = $projectId; fake = "http://127.0.0.1:$FakePort"; api = "http://127.0.0.1:$ApiPort"
  web = "http://127.0.0.1:$WebPort"; canvasUrl = "http://127.0.0.1:$WebPort/video/canvas/$projectId"
  statsUrl = "http://127.0.0.1:$FakePort/_stats"
}
[System.IO.File]::WriteAllText((Join-Path $Root 'smoke.json'), ($info | ConvertTo-Json), $utf8)
Write-Step '就绪'
$info | ConvertTo-Json
