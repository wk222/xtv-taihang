# 付费闸门（M1）验收脚本：只跑与闸门相关的包，串行，逐步计时，任何一步红则整体红。
# 用法（任意目录）：
#   pwsh -NoProfile -File taihang\scripts\verify_gate.ps1            # 三步全跑
#   pwsh -NoProfile -File taihang\scripts\verify_gate.ps1 -Step 1    # 只跑第 1 步（单测，几秒）
#   pwsh -NoProfile -File taihang\scripts\verify_gate.ps1 -NoFast    # 不切到 F: 盘快速档，沿用当前环境
# 日志写到 $env:TEMP\verify_gate.log。
# 说明：
#   - 默认先加载 fast_env.ps1：测试集群与临时目录放 F:（NVMe），D: 是机械盘，一次刷盘 44 ms vs 0.5 ms。
#     F: 不存在时自动退回 D:，只是慢。来龙去脉见 docs\太行tabtv二开_开发环境提速_2026-11-29.md。
#   - 集成步骤会往共享测试集群里建测试库，收尾时跑 `tools/testpg clean` 清掉（集群与模板留着，下次免 initdb）。
#   - C 盘空间紧，临时目录与 PG 二进制目录不会落在 C:。
param([int[]]$Step = @(1, 2, 3), [switch]$NoFast)
$ErrorActionPreference = 'Continue'
[Console]::OutputEncoding = [Text.Encoding]::UTF8

$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)   # taihang\scripts -> taihang -> 仓库根
if (-not $NoFast) { . (Join-Path $PSScriptRoot 'fast_env.ps1') }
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

# 收尾：清掉本轮在共享集群里留下的测试库（不影响结果判定；清不掉只记日志）
if ($Step -contains 2 -or $Step -contains 3) {
    $sw = [Diagnostics.Stopwatch]::StartNew()
    $cleanOut = & go run ./tools/testpg clean 2>&1 | Out-String
    Add-Content -LiteralPath $log -Value ("=== 清理测试库  exit={0}  {1:N1}s`n{2}" -f $LASTEXITCODE, $sw.Elapsed.TotalSeconds, $cleanOut) -Encoding utf8
}

($results | Format-Table -AutoSize | Out-String -Width 200)
Write-Output "详细输出：$log"
if (($results | Where-Object { $_.exit -ne 0 }).Count -gt 0) { Write-Output 'RESULT: FAIL'; exit 1 }
Write-Output 'RESULT: ALL OK'
exit 0
