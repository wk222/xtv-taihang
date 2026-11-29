# 付费闸门（M1）验收脚本：只跑与闸门相关的包，串行，逐步计时，任何一步红则整体红。
# 用法（任意目录）：
#   pwsh -NoProfile -File taihang\scripts\verify_gate.ps1            # 三步全跑，约 6 分钟
#   pwsh -NoProfile -File taihang\scripts\verify_gate.ps1 -Step 1    # 只跑第 1 步（单测，几秒）
# 日志写到 $env:TEMP\verify_gate.log。
# 说明：测试用的内嵌 PG 会往 TEMP/TMP 与 TABTV_PG_HOME 写大量文件，C 盘空间紧，所以默认都指到 D 盘。
param([int[]]$Step = @(1, 2, 3))
$ErrorActionPreference = 'Continue'
[Console]::OutputEncoding = [Text.Encoding]::UTF8

$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)   # taihang\scripts -> taihang -> 仓库根
if (-not $env:TABTV_PG_HOME) { $env:TABTV_PG_HOME = 'D:\tabtv\pg' }
if (-not $env:TEMP -or $env:TEMP -like 'C:*') { $env:TEMP = 'D:\tabtv\tmp'; $env:TMP = 'D:\tabtv\tmp' }
New-Item -ItemType Directory -Force -Path $env:TEMP | Out-Null
Set-Location (Join-Path $root 'backend')

$log = Join-Path $env:TEMP 'verify_gate.log'
Remove-Item $log -ErrorAction SilentlyContinue

$steps = @(
    @{ name = '单测：gate/content/canvas/agent tools/generation'
       args = @('test', '-count=1', './internal/gate/...', './internal/content/...', './internal/canvas/...', './internal/agent/tools/...', './internal/generation/...') },
    @{ name = '集成：迁移 + gate + generation'
       args = @('test', '-tags=integration', '-count=1', './internal/platform/migrate/...', './internal/gate/...', './internal/generation/...') },
    @{ name = '桌面：端到端 + 路由契约'
       args = @('test', '-count=1', '-timeout', '20m', '-run', 'TestGateE2E|TestContract', './desktop/') }
)

$results = @()
for ($i = 0; $i -lt $steps.Count; $i++) {
    if ($Step -notcontains ($i + 1)) { continue }
    $s = $steps[$i]
    $sw = [Diagnostics.Stopwatch]::StartNew()
    $out = & go @($s.args) 2>&1 | Out-String
    $code = $LASTEXITCODE
    $sw.Stop()
    Add-Content -LiteralPath $log -Value ("=== {0}  exit={1}  {2:N1}s`n{3}" -f $s.name, $code, $sw.Elapsed.TotalSeconds, $out) -Encoding utf8
    $results += [pscustomobject]@{ step = $s.name; exit = $code; seconds = [math]::Round($sw.Elapsed.TotalSeconds, 1) }
}

($results | Format-Table -AutoSize | Out-String -Width 200)
Write-Output "详细输出：$log"
if (($results | Where-Object { $_.exit -ne 0 }).Count -gt 0) { Write-Output 'RESULT: FAIL'; exit 1 }
Write-Output 'RESULT: ALL OK'
exit 0
