<#
.SYNOPSIS
  起 / 停「真跑」依赖的三个外部服务：muse2api（免费视频）、secretary-api（免费文本 LLM）、AgentGo（常驻网关，评审会的另一种发言人）。
  已在监听的端口不重起；本脚本起的进程记在 <Root>\ext_pids.json，`-Stop` 只停这些。

.EXAMPLE
  pwsh -File taihang\scripts\real_deps.ps1 -Muse -Secretary -AgentGo
  pwsh -File taihang\scripts\real_deps.ps1 -Stop
#>
param(
  [string]$Root = $(if ($env:REAL_ROOT) { $env:REAL_ROOT } else { 'F:\tabtv_fast\real' }),
  [switch]$Muse, [switch]$Secretary, [switch]$AgentGo, [switch]$Stop,
  [int]$MusePort = 18610, [int]$SecretaryPort = 18090, [int]$AgentGoPort = 8787,
  [string]$MuseLauncher = 'D:\AI短剧\.cache\start_muse2api.py',
  [string]$SecretaryDir = 'D:\云电脑穿透\secretary-api',
  [string]$AgentGoExe = 'C:\Users\wgk\Documents\GitHub\agentgo\bin\agentgo.exe'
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
    # 用你已有的二进制与你本机的数据目录（模型、额度都是你配好的）；评审会话会以 council-* 为名留在它的库里
    $p = Start-Process -FilePath $AgentGoExe -ArgumentList '--serve' -WorkingDirectory (Split-Path $AgentGoExe) -WindowStyle Hidden -PassThru
    $pids['agentgo'] = $p.Id; Save; Wait-Port $AgentGoPort 90 'AgentGo'; "AgentGo 就绪 (PID $($p.Id))"
  }
}
