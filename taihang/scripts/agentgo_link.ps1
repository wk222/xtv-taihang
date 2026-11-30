<#
.SYNOPSIS
  把 tabtv 的外部智能体工具与技能接到 AgentGo：写 tools.json（HTTP 声明式工具）和 skills\<code>\SKILL.md。

.DESCRIPTION
  清单与技能都由 tabtv 自己吐（GET /api/v1/ext/tools/manifest、/ext/skills），本脚本只负责搬运，不含任何工具定义：
  tabtv 改了工具，重跑本脚本即可，两边不会漂。
  - tools.json：只替换 tabtv_ 开头的条目，别的声明原样保留；写之前备份成 tools.json.bak-<时间>；原子写。
  - 技能：每个技能一个目录，覆盖其中的 SKILL.md。
  接上之后 AgentGo 需要重新加载工具（重启 agentgo --serve，或在它的界面里刷新工具）。

  安全：提交视频走 tabtv 的付费闸门，停在「等待批准」；清单里没有批准工具。tabtv 的接口只监听本机回环地址。

.EXAMPLE
  pwsh -NoProfile -File taihang\scripts\agentgo_link.ps1                 # 接到真实 AgentGo（%LOCALAPPDATA%）
  pwsh -NoProfile -File taihang\scripts\agentgo_link.ps1 -DryRun         # 只打印将写什么
  pwsh -NoProfile -File taihang\scripts\agentgo_link.ps1 -AgentGoData F:\tabtv_fast\agentgo_data
#>
param(
  [string]$Tabtv = 'http://127.0.0.1:8180',
  [string]$AgentGoData = $env:LOCALAPPDATA,
  [switch]$DryRun
)
$ErrorActionPreference = 'Stop'
$Tabtv = $Tabtv.TrimEnd('/')

function Get-Json($url) { Invoke-RestMethod -Uri $url -Method Get -TimeoutSec 15 }

$manifest = Get-Json "$Tabtv/api/v1/ext/tools/manifest?base=$([uri]::EscapeDataString($Tabtv))"
if (-not $manifest.tools -or $manifest.tools.Count -eq 0) { throw 'tabtv 返回的清单里没有工具' }

$toolsPath = Join-Path $AgentGoData 'tools.json'
$existing = @()
if (Test-Path $toolsPath) {
  $cur = Get-Content $toolsPath -Raw -Encoding UTF8 | ConvertFrom-Json
  $existing = @($cur.tools | Where-Object { $_.name -notlike 'tabtv_*' })
}
$merged = [ordered]@{ version = 1; tools = @($existing) + @($manifest.tools) }
$json = $merged | ConvertTo-Json -Depth 30

$skills = (Get-Json "$Tabtv/api/v1/ext/skills").items
Write-Host ("tabtv 工具 {0} 个（保留 AgentGo 原有的非 tabtv 工具 {1} 个）；技能 {2} 个" -f $manifest.tools.Count, $existing.Count, @($skills).Count)
if ($DryRun) { Write-Host "[DryRun] 将写入 $toolsPath"; $manifest.tools | ForEach-Object { Write-Host ("  {0}  risk={1} mutating={2}" -f $_.name, $_.risk, $_.mutating) }; return }

New-Item -ItemType Directory -Force $AgentGoData | Out-Null
if (Test-Path $toolsPath) { Copy-Item $toolsPath "$toolsPath.bak-$(Get-Date -Format yyyyMMdd-HHmmss)" }
$tmp = "$toolsPath.tmp"
[System.IO.File]::WriteAllText($tmp, $json + "`n", (New-Object System.Text.UTF8Encoding $false))
Move-Item $tmp $toolsPath -Force
Write-Host "已写 $toolsPath"

foreach ($s in $skills) {
  $dir = Join-Path $AgentGoData ("skills\" + $s.code)
  New-Item -ItemType Directory -Force $dir | Out-Null
  $md = Invoke-RestMethod -Uri "$Tabtv/api/v1/ext/skills/$($s.code)/SKILL.md" -Method Get -TimeoutSec 15
  [System.IO.File]::WriteAllText((Join-Path $dir 'SKILL.md'), [string]$md, (New-Object System.Text.UTF8Encoding $false))
  Write-Host "已写技能 $($s.code)"
}
Write-Host '完成。让 AgentGo 重新加载工具后，对话里就能调用 tabtv_* 了。'
