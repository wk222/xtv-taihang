<#
.SYNOPSIS
  生成 xtv 自己的图标与字标（取代上游 tabtv 的蓝紫播放键 logo）：暖琥珀渐变圆角方块 + 白色狗爪印 + 爪心里的播放键。

.DESCRIPTION
  只用 .NET System.Drawing（Windows 自带），不依赖 Python / 网络。输出（直接覆盖）：
    build\appicon.png                         1024，macOS / 通用
    build\windows\appicon.ico                 16~256 多尺寸（exe 图标、窗口图标、安装包）
    frontend\public\favicon.ico               同上
    frontend\public\brand\favicon-32.png / apple-touch-icon.png / logo-mark.png(256)
    frontend\public\brand\logo-word.png       「xtv」字标（高 192，宽按文字算）
  改了之后要重新 `pnpm generate` + build_desktop.ps1，图标才会进 exe。

.EXAMPLE
  pwsh -File taihang\scripts\make_brand.ps1
#>
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$D = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias

function RoundRect($x, $y, $w, $h, $r) {
  $p = New-Object System.Drawing.Drawing2D.GraphicsPath
  $d = $r * 2
  $p.AddArc($x, $y, $d, $d, 180, 90); $p.AddArc($x + $w - $d, $y, $d, $d, 270, 90)
  $p.AddArc($x + $w - $d, $y + $h - $d, $d, $d, 0, 90); $p.AddArc($x, $y + $h - $d, $d, $d, 90, 90)
  $p.CloseFigure(); return $p
}
function Ellipse($g, $brush, $cx, $cy, $rw, $rh, $deg, $S) {
  $st = $g.Save()
  $g.TranslateTransform($cx * $S, $cy * $S); $g.RotateTransform($deg)
  $g.FillEllipse($brush, -$rw * $S, -$rh * $S, 2 * $rw * $S, 2 * $rh * $S)
  $g.Restore($st)
}

# 画一个 S×S 的图标。$bleed：圆角方块四周留白比例（1024 的 macOS 图标留 10%，小图标不留）。
function New-Mark([int]$S, [double]$bleed) {
  $bmp = New-Object System.Drawing.Bitmap $S, $S, ([System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
  $g = [System.Drawing.Graphics]::FromImage($bmp)
  $g.SmoothingMode = $D; $g.PixelOffsetMode = 'HighQuality'; $g.Clear([System.Drawing.Color]::Transparent)
  $m = $S * $bleed; $w = $S - 2 * $m
  $path = RoundRect $m $m $w $w ($w * 0.22)
  $grad = New-Object System.Drawing.Drawing2D.LinearGradientBrush ([System.Drawing.PointF]::new($m, $m)), ([System.Drawing.PointF]::new($m + $w, $m + $w)), ([System.Drawing.Color]::FromArgb(255, 251, 191, 36)), ([System.Drawing.Color]::FromArgb(255, 194, 65, 12))
  $g.FillPath($grad, $path)
  # 爪印（在方块内按比例排）：1 个大爪垫 + 4 个趾
  $white = New-Object System.Drawing.SolidBrush ([System.Drawing.Color]::FromArgb(255, 255, 251, 235))
  $u = $w / $S; $ox = $m / $S   # 把 0..1 的版面坐标映射到方块内
  function P($v) { $ox + $v * $u }
  Ellipse $g $white (P 0.50) (P 0.64) ($u * 0.25) ($u * 0.20) 0 $S
  Ellipse $g $white (P 0.21) (P 0.46) ($u * 0.085) ($u * 0.115) -25 $S
  Ellipse $g $white (P 0.385) (P 0.27) ($u * 0.09) ($u * 0.12) -8 $S
  Ellipse $g $white (P 0.615) (P 0.27) ($u * 0.09) ($u * 0.12) 8 $S
  Ellipse $g $white (P 0.79) (P 0.46) ($u * 0.085) ($u * 0.115) 25 $S
  # 爪垫里的播放键
  $dark = New-Object System.Drawing.SolidBrush ([System.Drawing.Color]::FromArgb(255, 154, 52, 18))
  $cx = P 0.515; $cy = P 0.64; $r = $u * 0.115
  $tri = @([System.Drawing.PointF]::new(($cx - $r * 0.8) * $S, ($cy - $r) * $S), [System.Drawing.PointF]::new(($cx - $r * 0.8) * $S, ($cy + $r) * $S), [System.Drawing.PointF]::new(($cx + $r * 1.1) * $S, $cy * $S))
  $g.FillPolygon($dark, $tri)
  $g.Dispose(); return $bmp
}
function Resize($bmp, [int]$n) {
  $o = New-Object System.Drawing.Bitmap $n, $n, ([System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
  $g = [System.Drawing.Graphics]::FromImage($o)
  $g.InterpolationMode = 'HighQualityBicubic'; $g.SmoothingMode = $D; $g.PixelOffsetMode = 'HighQuality'
  $g.Clear([System.Drawing.Color]::Transparent); $g.DrawImage($bmp, 0, 0, $n, $n); $g.Dispose(); return $o
}
function PngBytes($bmp) { $ms = New-Object System.IO.MemoryStream; $bmp.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png); return $ms.ToArray() }
function Write-Ico($path, $sizes, $master) {
  $imgs = foreach ($n in $sizes) { , @($n, (PngBytes (Resize $master $n))) }
  $ms = New-Object System.IO.MemoryStream; $bw = New-Object System.IO.BinaryWriter $ms
  $bw.Write([uint16]0); $bw.Write([uint16]1); $bw.Write([uint16]$imgs.Count)
  $off = 6 + 16 * $imgs.Count
  foreach ($i in $imgs) {
    $n = $i[0]; $b = $i[1]
    $bw.Write([byte]($(if ($n -ge 256) { 0 } else { $n }))); $bw.Write([byte]($(if ($n -ge 256) { 0 } else { $n })))
    $bw.Write([byte]0); $bw.Write([byte]0); $bw.Write([uint16]1); $bw.Write([uint16]32)
    $bw.Write([uint32]$b.Length); $bw.Write([uint32]$off); $off += $b.Length
  }
  foreach ($i in $imgs) { $bw.Write([byte[]]$i[1]) }
  $bw.Flush(); [System.IO.File]::WriteAllBytes($path, $ms.ToArray())
}
function Save-Png($bmp, $rel) { $bmp.Save((Join-Path $repo $rel), [System.Drawing.Imaging.ImageFormat]::Png); Write-Output "写入 $rel" }

# 1) 大图标：留白 10%（与 macOS 图标规范一致）；其余尺寸方块铺满，小尺寸才看得清
$big = New-Mark 1024 0.10
Save-Png $big 'build\appicon.png'
$full = New-Mark 1024 0.0
Write-Ico (Join-Path $repo 'build\windows\appicon.ico') @(16, 24, 32, 48, 64, 128, 256) $full; Write-Output '写入 build\windows\appicon.ico'
Write-Ico (Join-Path $repo 'frontend\public\favicon.ico') @(16, 32, 48) $full; Write-Output '写入 frontend\public\favicon.ico'
Save-Png (Resize $full 32) 'frontend\public\brand\favicon-32.png'
Save-Png (Resize $full 180) 'frontend\public\brand\apple-touch-icon.png'
Save-Png (Resize $full 256) 'frontend\public\brand\logo-mark.png'

# 2) 字标：xtv（透明底，高 192；颜色是琥珀渐变，深浅主题都看得清）
$font = $null
foreach ($name in 'Segoe UI Black', 'Arial Black', 'Segoe UI') {
  try { $f = New-Object System.Drawing.Font($name, 120, [System.Drawing.FontStyle]::Bold, [System.Drawing.GraphicsUnit]::Pixel); if ($f.Name -eq $name) { $font = $f; break } } catch {}
}
if (-not $font) { throw '没有可用字体' }
$tmp = New-Object System.Drawing.Bitmap 10, 10; $gm = [System.Drawing.Graphics]::FromImage($tmp)
$sz = $gm.MeasureString('xtv', $font, 2000, [System.Drawing.StringFormat]::GenericTypographic); $gm.Dispose()
$tw = [int][Math]::Ceiling($sz.Width) + 8; $th = [int][Math]::Ceiling($sz.Height)
$wb = New-Object System.Drawing.Bitmap $tw, $th, ([System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
$g = [System.Drawing.Graphics]::FromImage($wb); $g.SmoothingMode = $D; $g.TextRenderingHint = 'AntiAliasGridFit'; $g.Clear([System.Drawing.Color]::Transparent)
$br = New-Object System.Drawing.Drawing2D.LinearGradientBrush ([System.Drawing.Rectangle]::new(0, 0, $tw, $th)), ([System.Drawing.Color]::FromArgb(255, 245, 158, 11)), ([System.Drawing.Color]::FromArgb(255, 194, 65, 12)), 0.0
$g.DrawString('xtv', $font, $br, 4, 0, [System.Drawing.StringFormat]::GenericTypographic); $g.Dispose()
# 裁掉上下空白，再统一缩放到高 192
$rect = [System.Drawing.Rectangle]::new(0, 0, $tw, $th); $minY = $th; $maxY = 0
for ($y = 0; $y -lt $th; $y += 1) { for ($x = 0; $x -lt $tw; $x += 3) { if ($wb.GetPixel($x, $y).A -gt 20) { if ($y -lt $minY) { $minY = $y }; if ($y -gt $maxY) { $maxY = $y }; break } } }
$ch = $maxY - $minY + 1; $crop = $wb.Clone([System.Drawing.Rectangle]::new(0, $minY, $tw, $ch), $wb.PixelFormat)
$H = 192; $W = [int]($tw * $H / $ch)
$out = New-Object System.Drawing.Bitmap $W, $H, ([System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
$g = [System.Drawing.Graphics]::FromImage($out); $g.InterpolationMode = 'HighQualityBicubic'; $g.Clear([System.Drawing.Color]::Transparent); $g.DrawImage($crop, 0, 0, $W, $H); $g.Dispose()
Save-Png $out 'frontend\public\brand\logo-word.png'
Write-Output ("字体 {0}，字标 {1}x{2}" -f $font.Name, $W, $H)
