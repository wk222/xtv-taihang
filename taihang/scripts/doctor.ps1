<#
.SYNOPSIS
  太行 xtv 开发环境自检：一把说清楚这台机器能不能构建、测试、打包。

.DESCRIPTION
  只读检查，不改任何东西。每项输出 OK / WARN / FAIL 与一句话修复建议：
    Go（go.mod 要求 1.26，旧版会自动下载工具链但首次很慢）
    Node（.nvmrc 要求 20.20.0；pnpm 对不符的版本只是警告，但 CI 用的是 .nvmrc）
    pnpm（packageManager 钉的 10.32.1；corepack 没开时提示）
    wails3（build/bin/tools/wails3.exe 或 XTV_WAILS3；缺了构建脚本会自动装，这里只提示版本）
    ffmpeg / ffprobe（QC 抽帧与真实 ffmpeg 测试依赖；ffbin 还会用随包 third_party 那份）
    内嵌 PostgreSQL 二进制（build/third_party/postgres；make pg / fetch-third-party.sh 下载）
    排版字体（backend/assets/fonts；make fonts）
    NSIS（打 Windows 安装包要 makensis）
  退出码：有 FAIL 为 1，否则 0（WARN 不算失败）。

.EXAMPLE
  pwsh -File taihang/scripts/doctor.ps1
#>
$ErrorActionPreference = 'Continue'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$fails = 0; $warns = 0

function Check($name, [scriptblock]$probe) {
  $r = & $probe
  switch ($r.Level) {
    'ok'   { Write-Host ("  OK   {0}：{1}" -f $name, $r.Msg) }
    'warn' { Write-Host ("  WARN {0}：{1}" -f $name, $r.Msg); $script:warns++ }
    'fail' { Write-Host ("  FAIL {0}：{1}" -f $name, $r.Msg); $script:fails++ }
  }
}
function Verdict($level, $msg) { @{ Level = $level; Msg = $msg } }

Write-Host "xtv doctor（仓库：$repo）"

Check 'Go' {
  $v = try { (go version 2>$null) -replace 'go version go','' -replace ' .*','' } catch { '' }
  if (-not $v) { Verdict 'fail' '没有 go。装 Go 1.26+（go.mod 指定）'; return }
  if ([version]$v -ge [version]'1.26.0') { Verdict 'ok' "go $v" }
  else { Verdict 'warn' "go $v < 1.26，首次构建会自动下载工具链（慢但能用）；建议升级" }
}

Check 'Node' {
  $want = (Get-Content (Join-Path $repo '.nvmrc') -Raw).Trim()
  $v = try { (node --version 2>$null) -replace '^v','' } catch { '' }
  if (-not $v) { Verdict 'fail' "没有 node。用 fnm/nvm-windows 装 $want"; return }
  if ($v -eq $want) { Verdict 'ok' "node $v" }
  else { Verdict 'warn' "node $v ≠ .nvmrc 的 $want：pnpm 会警告、产物可能与 CI 不一致；`n`n    fnm use 或 nvm use $want" }
}

Check 'pnpm' {
  $v = try { pnpm --version 2>$null } catch { '' }
  if (-not $v) { Verdict 'fail' '没有 pnpm。corepack enable && corepack prepare pnpm@10.32.1 --activate'; return }
  if ($v -eq '10.32.1') { Verdict 'ok' "pnpm $v" }
  else { Verdict 'warn' "pnpm $v ≠ 钉的 10.32.1（package.json packageManager）" }
}

Check 'wails3' {
  $cand = @()
  if ($env:XTV_WAILS3) { $cand += $env:XTV_WAILS3 }
  $cand += Join-Path $repo 'build\bin\tools\wails3.exe'
  $found = $cand | Where-Object { Test-Path $_ } | Select-Object -First 1
  if ($found) {
    $out = try { & $found version 2>$null | Select-Object -First 1 } catch { '' }
    Verdict 'ok' "$found（$out）"
  } else {
    Verdict 'warn' '未安装。首次构建会自动装 v3.1.0 到 build\bin\tools\；也可 go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0'
  }
}

Check 'ffmpeg' {
  $inTp = Test-Path (Join-Path $repo 'build\third_party\ffmpeg\windows-amd64\bin\ffmpeg.exe')
  $inPath = [bool](Get-Command ffmpeg -ErrorAction SilentlyContinue)
  if ($inTp -and $inPath) { Verdict 'ok' '随包 third_party 与 PATH 都有' }
  elseif ($inTp) { Verdict 'ok' '随包 third_party 有（ffbin 优先用它）' }
  elseif ($inPath) { Verdict 'warn' '只有 PATH 里的 ffmpeg；发布打包需要随包那份：bash build/fetch-third-party.sh ffmpeg windows-amd64' }
  else { Verdict 'fail' '没有 ffmpeg：bash build/fetch-third-party.sh ffmpeg windows-amd64（QC 抽帧与剪辑都需要）' }
}

Check '内嵌 PostgreSQL' {
  if (Test-Path (Join-Path $repo 'build\third_party\postgres\windows-amd64\bin\postgres.exe')) { Verdict 'ok' 'third_party 已就位' }
  elseif (Test-Path (Join-Path $repo 'build\third_party\postgres')) { Verdict 'ok' 'third_party 有（非 Windows 或部分就位）' }
  else { Verdict 'warn' '未下载：bash build/fetch-third-party.sh postgres windows-amd64（桌面运行与 test-it 都要）' }
}

Check '排版字体' {
  if (Get-ChildItem (Join-Path $repo 'backend\assets\fonts') -Filter *.otf -ErrorAction SilentlyContinue | Select-Object -First 1) { Verdict 'ok' 'backend/assets/fonts 有 otf' }
  else { Verdict 'warn' '未下载：bash build/fetch-fonts.sh（go test 依赖它）' }
}

Check 'NSIS' {
  if (Get-Command makensis -ErrorAction SilentlyContinue) { Verdict 'ok' 'makensis 在 PATH' }
  else { Verdict 'warn' '没有 makensis：只影响 make package 打安装包，不影响构建与测试；choco install nsis' }
}

Write-Host ''
if ($fails -gt 0) { Write-Host "FAIL $fails 项（WARN $warns）——先修 FAIL 再构建"; exit 1 }
if ($warns -gt 0) { Write-Host "可用，但有 $warns 项 WARN"; exit 0 }
Write-Host '全部就绪'; exit 0
