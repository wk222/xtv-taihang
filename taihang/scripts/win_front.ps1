# 把指定进程的主窗口放到前台并报告窗口位置（验收桌面版截图用）。用法：win_front.ps1 -Name tabtv
param([string]$Name = 'tabtv')
Add-Type @'
using System; using System.Runtime.InteropServices;
public class WF {
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int c);
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int L, T, R, B; }
}
'@
$p = Get-Process $Name -ErrorAction Stop | Where-Object { $_.MainWindowHandle -ne 0 } | Select-Object -First 1
if (-not $p) { throw "没有 $Name 的主窗口" }
[WF]::ShowWindow($p.MainWindowHandle, 9) | Out-Null
[WF]::SetForegroundWindow($p.MainWindowHandle) | Out-Null
$r = New-Object WF+RECT
[WF]::GetWindowRect($p.MainWindowHandle, [ref]$r) | Out-Null
"pid=$($p.Id) title=[$($p.MainWindowTitle)] rect=$($r.L),$($r.T),$($r.R),$($r.B)"
