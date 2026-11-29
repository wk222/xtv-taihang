# 评审会（M3）验收脚本：只跑与评审会 / 闸门相关的包，串行，逐步计时，任何一步红则整体红。
# 用法（任意目录）：
#   pwsh -NoProfile -File taihang\scripts\verify_council.ps1              # 三步全跑
#   pwsh -NoProfile -File taihang\scripts\verify_council.ps1 -Step 1      # 只跑第 1 步（单测 + 竞态检测，十几秒）
#   pwsh -NoProfile -File taihang\scripts\verify_council.ps1 -Full        # 第 3 步改跑整个 desktop 包（约 7 分钟）
#   pwsh -NoProfile -File taihang\scripts\verify_council.ps1 -NoFast      # 不切到 F: 盘快速档，沿用当前环境
#   pwsh -NoProfile -File taihang\scripts\verify_council.ps1 -NoRace      # 第 1 步不开竞态检测
# 日志写到 $env:TEMP\verify_council.log。
# 说明：
#   - 第 1 步默认带 -race：评审会的评审并行发言、共享一份记录，竞态检测抓到过一次（测试替身的深拷贝写了引擎正在读的内存）。
#   - 第 2 步的迁移集成测试里写死了表数，也会回滚 09001：新增 09xxx 迁移后这里最先红。
#   - 第 3 步默认只跑与本里程碑相关的端到端（评审会 / 闸门 / 路由契约）；-Full 跑整个 desktop 包，改了装配、目录、设置时用。
#   - 默认先加载 fast_env.ps1（测试集群与临时目录放 F: 的 NVMe）。来龙去脉见 docs\太行tabtv二开_开发环境提速_2026-11-29.md。
#   - 集成步骤会往共享测试集群里建测试库，收尾时跑 `tools/testpg clean` 清掉（集群与模板留着，下次免 initdb）。
param([int[]]$Step = @(1, 2, 3), [switch]$NoFast, [switch]$NoRace, [switch]$Full)
$ErrorActionPreference = 'Continue'
[Console]::OutputEncoding = [Text.Encoding]::UTF8

$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)   # taihang\scripts -> taihang -> 仓库根
if (-not $NoFast) { . (Join-Path $PSScriptRoot 'fast_env.ps1') }
if (-not $env:TABTV_PG_HOME) { $env:TABTV_PG_HOME = 'D:\tabtv\pg' }
if (-not $env:TEMP -or $env:TEMP -like 'C:*') { $env:TEMP = 'D:\tabtv\tmp'; $env:TMP = 'D:\tabtv\tmp' }
New-Item -ItemType Directory -Force -Path $env:TEMP | Out-Null
Set-Location (Join-Path $root 'backend')

$log = Join-Path $env:TEMP 'verify_council.log'
Remove-Item $log -ErrorAction SilentlyContinue

$unit = @('test', '-count=1')
if (-not $NoRace) { $unit += '-race' }
$unit += @('./internal/council/...', './internal/gate/...', './internal/platform/settings/...')

$desktopRun = if ($Full) { @() } else { @('-run', 'TestCouncilE2E|TestGateE2E|TestContract') }

$steps = @(
    @{ name = $(if ($NoRace) { '单测：council/gate/settings' } else { '单测（-race）：council/gate/settings' })
       args = $unit },
    @{ name = '集成：迁移 + council + gate + generation'
       args = @('test', '-tags=integration', '-count=1', './internal/platform/migrate/...', './internal/council/...', './internal/gate/...', './internal/generation/...') },
    @{ name = $(if ($Full) { '桌面：整个 desktop 包' } else { '桌面：评审会 / 闸门端到端 + 路由契约' })
       args = @('test', '-count=1', '-timeout', '30m') + $desktopRun + @('./desktop/') }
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
