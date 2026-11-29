<#
.SYNOPSIS
  把「会反复写盘、还要刷盘」的东西指到 NVMe（F:），其余留在 D:。用 dot-source 加载，只影响当前这个 shell：

      . D:\tabtv\src\taihang\scripts\fast_env.ps1

.DESCRIPTION
  为什么：D: 是机械盘，一次刷盘（fsync）约 44 ms，F: 的 NVMe 只要约 0.5 ms —— 内嵌 PostgreSQL 每次提交都要刷盘，
  集成测试、桌面端到端、冒烟环境都慢在这里。实测（同一个测试、同一份二进制）：桌面端到端 D 盘 52～55 秒 → F 盘 22 秒；
  闸门集成 25 条 D 盘 27～29 秒 → F 盘 18 秒。来龙去脉见 docs\太行tabtv二开_开发环境提速_2026-11-29.md。

  搬的只有「会写的东西」：
    TABTV_TEST_PG_DIR  集成测试共用的内嵌 PG 集群（Go 测试工具认这个变量）
    TEMP / TMP         临时目录（桌面端到端在这里起 PG；go test 的编译产物也在这里）
    SMOKE_ROOT         浏览器冒烟环境的数据与日志（smoke_gate_up.ps1 / e2e_gate_ui.mjs 认这个变量）
    GOCACHE            Go 构建缓存。默认不搬：实测缓存热的时候构建+链接只要 2 秒，放哪都一样；加 -GoCache 才搬
  源码、node_modules、PG 二进制留在 D:（只读，被系统缓存后不慢）。

  空间：F: 约 46 GB 空闲。本脚本管的目录正常 < 3 GB（测试库跑完会清，见 verify_gate.ps1 / test_clean.ps1）。
  不在 F: 的机器上（或 F: 不存在）自动保持原配置，什么也不改。

  ⚠️ 为什么逻辑包在函数里、参数叫 FastRoot：dot-source 是在调用方的作用域里执行的，脚本顶层的变量会直接覆盖调用方的同名变量，
  而 PowerShell 变量名不分大小写。第一版用的参数叫 $Root，把 verify_gate.ps1 里的 $root（仓库根）覆盖成了 F:\tabtv_fast，
  验收脚本在 1 秒内整体红了。
#>
function Enable-TabtvFast {
  param(
    [string]$FastRoot = 'F:\tabtv_fast',
    [switch]$GoCache
  )
  $qualifier = Split-Path $FastRoot -Qualifier
  if (-not (Test-Path $qualifier)) {
    Write-Warning "$qualifier 不存在，保持原来的临时目录与测试集群位置（会比较慢）"
    return
  }
  foreach ($sub in 'tmp', 'test_pg', 'smoke') { New-Item -ItemType Directory -Force -Path (Join-Path $FastRoot $sub) | Out-Null }

  $env:TABTV_FAST_ROOT = $FastRoot
  $env:TEMP = Join-Path $FastRoot 'tmp'
  $env:TMP = $env:TEMP
  $env:TABTV_TEST_PG_DIR = Join-Path $FastRoot 'test_pg'
  $env:SMOKE_ROOT = Join-Path $FastRoot 'smoke'
  if (-not $env:TABTV_PG_HOME) { $env:TABTV_PG_HOME = 'D:\tabtv\pg' }   # PG 二进制：只读，留在 D:
  if ($GoCache) { $env:GOCACHE = Join-Path $FastRoot 'gocache' }

  Write-Output ("快速档已启用：TEMP/TMP={0}  测试集群={1}  冒烟数据={2}{3}" -f $env:TEMP, $env:TABTV_TEST_PG_DIR, $env:SMOKE_ROOT,
    $(if ($GoCache) { "  GOCACHE=$($env:GOCACHE)" } else { '' }))
}

Enable-TabtvFast @args
