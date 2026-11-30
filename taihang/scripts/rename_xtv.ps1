<#
.SYNOPSIS
  把「上游原样的 tabtv 源码」改成 xtv 的命名。合并上游之前，对上游的新代码先跑一遍，冲突就只剩真正的逻辑改动。

.DESCRIPTION
  用法（在合并用的临时目录或新分支的工作区里）：

      pwsh -NoProfile -File taihang\scripts\rename_xtv.ps1 -Path D:\某个上游检出目录 [-DryRun]

  规则（和 2026-11-30 那次全量改名完全一致）：
    - 文本里：tabtv→xtv，TABTV→XTV，Tabtv→Xtv；文件和目录名同样处理。
    - 保护不动：① 外部网址（http/https 开头的整段，例如 github.com/li904338203/tabtv/releases/... 第三方包还从那里下载）；
                ② `太行tabtv二开` 这个历史文档文件名（文档在 D:\AI短剧\docs，不改名）。
    - 跳过：node_modules、.git、.output、.nuxt、dist、go.sum、二进制与图片字体。
  ⚠️ 上游项目本身叫 tabtv。文档里写「上游 tabtv」的地方改名后会读成「上游 xtv」，要靠上下文理解；
     真正和上游对接的只有 git remote（upstream 指向 github.com/li904338203/tabtv）。
  幂等：对已经改过名的目录再跑一次，不会有任何改动。
#>
param(
  [Parameter(Mandatory)][string]$Path,
  [switch]$DryRun
)
$ErrorActionPreference = 'Stop'
$skipDirs = @('node_modules', '.git', '.output', '.nuxt', 'dist')
$skipExt = @('.png', '.jpg', '.jpeg', '.ico', '.icns', '.exe', '.zip', '.woff', '.woff2', '.ttf', '.gz', '.xz', '.dmg')
$protect = [regex]::new('(?i)https?://[^\s"''`)>\]]*|太行tabtv二开')
$utf8 = New-Object System.Text.UTF8Encoding $false

function Convert-Plain([string]$s) { $s.Replace('tabtv', 'xtv').Replace('TABTV', 'XTV').Replace('Tabtv', 'Xtv') }
function Convert-Text([string]$text) {
  $sb = New-Object System.Text.StringBuilder
  $pos = 0
  foreach ($m in $protect.Matches($text)) {
    [void]$sb.Append((Convert-Plain $text.Substring($pos, $m.Index - $pos)))
    [void]$sb.Append($m.Value)
    $pos = $m.Index + $m.Length
  }
  [void]$sb.Append((Convert-Plain $text.Substring($pos)))
  $sb.ToString()
}
function Test-Skipped([string]$full) {
  foreach ($seg in $full.Substring($Path.Length).Split([char[]]'\/', [StringSplitOptions]::RemoveEmptyEntries)) {
    if ($skipDirs -contains $seg) { return $true }
  }
  return $false
}

$Path = (Resolve-Path $Path).Path.TrimEnd('\')
$changed = 0
Get-ChildItem -LiteralPath $Path -Recurse -File -Force | ForEach-Object {
  if (Test-Skipped $_.FullName) { return }
  if ($_.Name -in @('go.sum', 'rename_xtv.ps1') -or $skipExt -contains $_.Extension.ToLower()) { return }
  $bytes = [System.IO.File]::ReadAllBytes($_.FullName)
  if ($bytes.Length -eq 0 -or ([System.Array]::IndexOf($bytes, [byte]0, 0, [Math]::Min(4096, $bytes.Length)) -ge 0)) { return }
  $text = $utf8.GetString($bytes)
  if ($text.IndexOf('tabtv', [StringComparison]::OrdinalIgnoreCase) -lt 0) { return }
  $new = Convert-Text $text
  if ($new -ne $text) {
    $changed++
    if (-not $DryRun) { [System.IO.File]::WriteAllText($_.FullName, $new, $utf8) }
  }
}
# 文件名与目录名：深的先改
$renamed = 0
Get-ChildItem -LiteralPath $Path -Recurse -Force | Sort-Object { $_.FullName.Length } -Descending | ForEach-Object {
  if (Test-Skipped $_.FullName) { return }
  if ($_.Name -match '(?i)tabtv' -and $_.Name -notlike '*太行tabtv*') {
    $renamed++
    if (-not $DryRun) { Rename-Item -LiteralPath $_.FullName -NewName (Convert-Plain $_.Name) }
  }
}
Write-Host ("{0}：改动文本文件 {1} 个，改名 {2} 个" -f $(if ($DryRun) { '试运行' } else { '完成' }), $changed, $renamed)
