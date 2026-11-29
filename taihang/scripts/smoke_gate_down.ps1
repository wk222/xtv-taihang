<#
.SYNOPSIS
  拆掉 smoke_gate_up.ps1 起的那一套进程（按 pids.json 杀进程树，再清孤儿 postgres）。数据目录保留，要清掉自己删。
#>
param([string]$Root = $(if ($env:SMOKE_ROOT) { $env:SMOKE_ROOT } else { 'D:\tabtv\tmp\smoke' }))
$ErrorActionPreference = 'Continue'
$file = Join-Path $Root 'pids.json'
if (Test-Path $file) {
  $pids = Get-Content $file -Raw | ConvertFrom-Json
  foreach ($name in $pids.PSObject.Properties.Name) {
    $procId = [int]$pids.$name
    if (Get-Process -Id $procId -ErrorAction SilentlyContinue) {
      taskkill /PID $procId /T /F *> $null
      Write-Output "已停止 $name (PID $procId)"
    }
  }
  Remove-Item $file -Force
} else {
  Write-Output '没有 pids.json（环境已拆过或没起过），只检查孤儿 postgres'
}

# 无窗口后端被强杀时内嵌 PG 会成为孤儿进程，一并清掉本数据目录下的 postgres。
# ⚠️ postgres 的命令行里路径是正斜杠（-D "D:/tabtv/tmp/smoke/data/pg"），拿反斜杠的 $Root 去匹配永远匹配不上 ——
#    第一版就这样漏掉了孤儿，下一次 -FreshData 删数据目录时因文件被占用而失败。
# ⚠️ 这一步不能挂在 pids.json 存在的分支里：pids.json 删掉之后孤儿还在，重跑本脚本必须还能清掉它。
$rootSlash = $Root -replace '\\', '/'
$cleaned = 0
Get-CimInstance Win32_Process -Filter "Name='postgres.exe'" -ErrorAction SilentlyContinue |
  Where-Object { $_.CommandLine -like "*$rootSlash*" -or $_.CommandLine -like "*$Root*" } |
  ForEach-Object { taskkill /PID $_.ProcessId /T /F *> $null; $cleaned += 1; Write-Output "已清理孤儿 postgres (PID $($_.ProcessId))" }
if ($cleaned -gt 0) { Start-Sleep -Seconds 2 }  # 等文件句柄释放，紧接着删数据目录才不会被占用
