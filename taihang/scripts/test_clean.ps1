<#
.SYNOPSIS
  清掉共享测试集群里累积的测试库（t_*），可选地停掉集群。集群本体与迁移好的模板库保留（下次免 initdb）。

.DESCRIPTION
  为什么要有它：每个测试进程都会从模板建一个自己的库（t_<pid>_<随机>），**不会自己删**。上游的 `make test-it`
  收尾时会跑 `tools/testpg clean`，但我们直接用 `go test` / verify_gate.ps1 跑，从没清过   ——
  2026-11-29 实测 D 盘上的测试集群累积了 79 个测试库，整个数据目录 31 万多个文件（删掉就花了 49 秒）。
  集群一旦非正常退出，重启时的崩溃恢复要把整个数据目录 fsync 一遍，机械盘上花了 120 多秒，
  超过测试工具的启动等待，25 条闸门集成测试全红。

  用法（先加载 fast_env.ps1，让它指到正确的集群目录）：
      pwsh -NoProfile -File taihang\scripts\test_clean.ps1          # 只清测试库
      pwsh -NoProfile -File taihang\scripts\test_clean.ps1 -Stop    # 清完再停集群
#>
param([switch]$Stop)
$ErrorActionPreference = 'Continue'
[Console]::OutputEncoding = [Text.Encoding]::UTF8
$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
if (-not $env:TABTV_PG_HOME) { $env:TABTV_PG_HOME = 'D:\tabtv\pg' }
if (-not $env:TEMP -or $env:TEMP -like 'C:*') { $env:TEMP = 'D:\tabtv\tmp'; $env:TMP = 'D:\tabtv\tmp' }
Set-Location (Join-Path $root 'backend')
go run ./tools/testpg clean
if ($Stop) { go run ./tools/testpg stop }
