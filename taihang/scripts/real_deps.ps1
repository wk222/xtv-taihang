<#
.SYNOPSIS
  起 / 停「真跑」依赖的三个外部服务：muse2api（免费视频）、secretary-api（免费文本 LLM）、AgentGo（常驻网关，评审会的另一种发言人）。
  已在监听的端口不重起；本脚本起的进程记在 <Root>\ext_pids.json，`-Stop` 只停这些。

.EXAMPLE
  pwsh -File taihang\scripts\real_deps.ps1 -Muse -Secretary -AgentGo
  pwsh -File taihang\scripts\real_deps.ps1 -Stop
#>
param(
  [string]$Root = $(if ($env:REAL_ROOT) { $env:REAL_ROOT } else { 'F:\xtv_fast\real' }),
  [switch]$Muse, [switch]$Secretary, [switch]$AgentGo, [switch]$Stop,
  [int]$MusePort = 18610, [int]$SecretaryPort = 18090, [int]$AgentGoPort = 8787,
  [string]$MuseLauncher = 'D:\AI短剧\.cache\start_muse2api.py',
  [string]$SecretaryDir = 'D:\云电脑穿透\secretary-api',
  [string]$AgentGoExe = $(if ($env:AGENTGO_EXE) { $env:AGENTGO_EXE } else { 'agentgo.exe' }),
  [string]$AgentGoData = 'F:\xtv_fast\agentgo_data',
  [string]$AgentGoModel = 'qwen/qwen3.7-max'
)
$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force $Root | Out-Null
$file = Join-Path $Root 'ext_pids.json'
$pids = [ordered]@{}
if (Test-Path $file) { (Get-Content $file -Raw | ConvertFrom-Json).PSObject.Properties | ForEach-Object { $pids[$_.Name] = $_.Value } }
function Test-Port($port) { [bool](Get-NetTCPConnection -State Listen -LocalPort $port -ErrorAction SilentlyContinue) }
function Save() { ($pids | ConvertTo-Json) | Set-Content -Path $file -Encoding utf8 }
function Wait-Port($port, $sec, $what) {
  $end = (Get-Date).AddSeconds($sec)
  while ((Get-Date) -lt $end) { if (Test-Port $port) { return }; Start-Sleep -Milliseconds 700 }
  throw "$what 在 $sec 秒内没有监听 :$port"
}

if ($Stop) {
  foreach ($k in @($pids.Keys)) {
    $id = [int]$pids[$k]
    if (Get-Process -Id $id -ErrorAction SilentlyContinue) { taskkill /PID $id /T /F | Out-Null; "已停止 $k (PID $id)" }
    $pids.Remove($k)
  }
  Save; return
}

if ($Muse) {
  if (Test-Port $MusePort) { 'muse2api 已在监听' } else {
    $p = Start-Process -FilePath python -ArgumentList "`"$MuseLauncher`"" -WindowStyle Hidden -PassThru
    $pids['muse2api'] = $p.Id; Save; Wait-Port $MusePort 90 'muse2api'; "muse2api 就绪 (PID $($p.Id))"
  }
}
if ($Secretary) {
  if (Test-Port $SecretaryPort) { 'secretary-api 已在监听' } else {
    $p = Start-Process -FilePath (Join-Path $SecretaryDir 'secretary-api.exe') -ArgumentList 'serve', '--addr', "127.0.0.1:$SecretaryPort", '--no-login' -WorkingDirectory $SecretaryDir -WindowStyle Hidden -PassThru
    $pids['secretary'] = $p.Id; Save; Wait-Port $SecretaryPort 30 'secretary-api'; "secretary-api 就绪 (PID $($p.Id))"
  }
}
if ($AgentGo) {
  if (Test-Port $AgentGoPort) { 'AgentGo 已在监听' } else {
    # 隔离的数据目录（XDG_DATA_HOME 指过去）：不碰你本机 AgentGo 的库与配置；评审会话以 council-* 为名留在这个临时库里。
    # 模型走本机 secretary-api；密钥只从环境变量 AGENTGO_API_KEY 取（它优先于 config.json），不写盘。
    if (-not $env:AGENTGO_API_KEY) { throw '要先设环境变量 AGENTGO_API_KEY（秘书的 sk-sec-… 密钥）' }
    New-Item -ItemType Directory -Force $AgentGoData | Out-Null
    $cfg = Join-Path $AgentGoData 'config.json'
    if (-not (Test-Path $cfg)) {
      $json = @{ llm = @{ api_base = "http://127.0.0.1:$SecretaryPort/v1"; model = $AgentGoModel }; governance = @{ control_mode = 'balanced' } } | ConvertTo-Json -Depth 5
      [System.IO.File]::WriteAllText($cfg, $json, (New-Object System.Text.UTF8Encoding $false))
    }
    $old = $env:XDG_DATA_HOME
    $env:XDG_DATA_HOME = $AgentGoData
    try { $p = Start-Process -FilePath $AgentGoExe -ArgumentList '--serve' -WorkingDirectory (Split-Path $AgentGoExe) -WindowStyle Hidden -PassThru }
    finally { $env:XDG_DATA_HOME = $old }
    $pids['agentgo'] = $p.Id; Save; Wait-Port $AgentGoPort 90 'AgentGo'; "AgentGo 就绪 (PID $($p.Id))，数据目录 $AgentGoData"
  }
}
