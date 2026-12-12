<#
.SYNOPSIS
Saves a PNG of one program's window (not the whole screen).

.DESCRIPTION
Captures the window with Win32 PrintWindow (PW_RENDERFULLCONTENT), so it
works even when other windows cover it. <app> is matched against process
names first (with or without .exe, plus a few short aliases), then against
window titles (any part, case-insensitive).

.EXAMPLE
.\Capture-Window.ps1 teams
.\Capture-Window.ps1 chrome.exe C:\temp\chrome.png
.\Capture-Window.ps1 "APS Core Team"
.\Capture-Window.ps1 -List
#>
[CmdletBinding()]
param(
    [Parameter(Position = 0)][string]$App,
    [Parameter(Position = 1)][string]$Output,
    [switch]$List
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$Usage = 'Usage: .\Capture-Window.ps1 <app> [output.png]   or   .\Capture-Window.ps1 -List'

$Aliases = @{
    'teams'  = 'ms-teams'
    'edge'   = 'msedge'
    'word'   = 'winword'
    'vscode' = 'code'
}

if (-not ('CaptureWindow.Native' -as [type])) {
    Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;

namespace CaptureWindow {
    public class Win {
        public IntPtr Handle;
        public int ProcessId;
        public string Title;
    }

    public static class Native {
        [StructLayout(LayoutKind.Sequential)]
        public struct RECT { public int Left, Top, Right, Bottom; }

        delegate bool EnumWindowsProc(IntPtr hWnd, IntPtr lParam);

        [DllImport("user32.dll")] static extern bool EnumWindows(EnumWindowsProc cb, IntPtr lParam);
        [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr hWnd);
        [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int GetWindowTextLength(IntPtr hWnd);
        [DllImport("user32.dll", CharSet = CharSet.Unicode)] static extern int GetWindowText(IntPtr hWnd, StringBuilder text, int max);
        [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr hWnd, out int pid);
        [DllImport("dwmapi.dll")] static extern int DwmGetWindowAttribute(IntPtr hWnd, int attr, out int value, int size);

        [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
        [DllImport("user32.dll")] public static extern bool IsIconic(IntPtr hWnd);
        [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr hWnd, int cmd);
        [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr hWnd, out RECT rect);
        [DllImport("user32.dll")] public static extern bool PrintWindow(IntPtr hWnd, IntPtr hdc, uint flags);

        const int DWMWA_CLOAKED = 14;

        // Visible, titled, top-level windows in z-order (topmost first).
        // Cloaked windows (suspended store apps, other virtual desktops) are
        // skipped: they report visible but show nothing.
        public static List<Win> TitledWindows() {
            var list = new List<Win>();
            EnumWindows(delegate (IntPtr h, IntPtr p) {
                if (!IsWindowVisible(h)) return true;
                int len = GetWindowTextLength(h);
                if (len == 0) return true;
                int cloaked;
                if (DwmGetWindowAttribute(h, DWMWA_CLOAKED, out cloaked, 4) == 0 && cloaked != 0) return true;
                var sb = new StringBuilder(len + 1);
                GetWindowText(h, sb, sb.Capacity);
                int pid;
                GetWindowThreadProcessId(h, out pid);
                list.Add(new Win { Handle = h, ProcessId = pid, Title = sb.ToString() });
                return true;
            }, IntPtr.Zero);
            return list;
        }
    }
}
'@
}
Add-Type -AssemblyName System.Drawing

# Real pixel sizes on scaled displays.
[void][CaptureWindow.Native]::SetProcessDPIAware()

function Get-TitledWindows {
    $names = @{}
    foreach ($w in [CaptureWindow.Native]::TitledWindows()) {
        if (-not $names.ContainsKey($w.ProcessId)) {
            $p = Get-Process -Id $w.ProcessId -ErrorAction SilentlyContinue
            $names[$w.ProcessId] = if ($p) { $p.ProcessName } else { '?' }
        }
        [pscustomobject]@{
            Process = $names[$w.ProcessId]
            Title   = $w.Title
            Handle  = $w.Handle
        }
    }
}

function Find-Window([string]$query) {
    $windows = @(Get-TitledWindows)
    $name = $query.Trim()
    if ($name -match '\.exe$') { $name = $name.Substring(0, $name.Length - 4) }
    if ($Aliases.ContainsKey($name.ToLowerInvariant())) { $name = $Aliases[$name.ToLowerInvariant()] }

    # 1. Process name (z-order: the window nearest the top wins).
    $byName = @($windows | Where-Object { $_.Process -ieq $name })
    if ($byName.Count -gt 0) { return $byName[0] }

    # 2. Any part of the title, case-insensitive.
    $needle = $query.Trim()
    $byTitle = @($windows | Where-Object { $_.Title.IndexOf($needle, [StringComparison]::OrdinalIgnoreCase) -ge 0 })
    if ($byTitle.Count -gt 0) { return $byTitle[0] }
    return $null
}

function Show-List {
    $rows = @(Get-TitledWindows | Sort-Object Process, Title)
    if ($rows.Count -eq 0) {
        Write-Output 'No visible windows with a title.'
        return
    }
    $rows | Format-Table -AutoSize Process, Title | Out-String -Width 300 | Write-Output
}

if ($List -or -not $App) {
    if (-not $App -and -not $List) { Write-Output $Usage; Write-Output '' }
    Show-List
    exit 0
}

try {
    $win = Find-Window $App
    if (-not $win) {
        throw "No open window found for '$App'. Run with -List to see what is open."
    }
    $h = [IntPtr]$win.Handle

    if ([CaptureWindow.Native]::IsIconic($h)) {
        [void][CaptureWindow.Native]::ShowWindow($h, 9) # SW_RESTORE
        Start-Sleep -Milliseconds 700
    }

    $rect = New-Object CaptureWindow.Native+RECT
    if (-not [CaptureWindow.Native]::GetWindowRect($h, [ref]$rect)) {
        throw "Could not read the size of '$($win.Title)'."
    }
    $width = $rect.Right - $rect.Left
    $height = $rect.Bottom - $rect.Top
    if ($width -le 0 -or $height -le 0) {
        throw "Window '$($win.Title)' has no size (${width}x${height}). It may be hidden or minimised to the tray."
    }

    if (-not $Output) {
        $stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
        $Output = Join-Path ([Environment]::GetFolderPath('MyPictures')) "$($win.Process)-$stamp.png"
    } elseif (-not [IO.Path]::IsPathRooted($Output)) {
        $Output = Join-Path (Get-Location).Path $Output
    }
    $Output = [IO.Path]::GetFullPath($Output)
    $dir = Split-Path -Parent $Output
    if ($dir -and -not (Test-Path -LiteralPath $dir)) {
        [void](New-Item -ItemType Directory -Path $dir)
    }

    $bitmap = $null
    $graphics = $null
    try {
        $bitmap = New-Object System.Drawing.Bitmap $width, $height
        $graphics = [System.Drawing.Graphics]::FromImage($bitmap)
        $hdc = $graphics.GetHdc()
        try {
            $ok = [CaptureWindow.Native]::PrintWindow($h, $hdc, 2) # PW_RENDERFULLCONTENT
        } finally {
            $graphics.ReleaseHdc($hdc)
        }
        if (-not $ok) {
            throw "Windows could not capture '$($win.Title)' (PrintWindow failed)."
        }
        $bitmap.Save($Output, [System.Drawing.Imaging.ImageFormat]::Png)
    } finally {
        if ($graphics) { $graphics.Dispose() }
        if ($bitmap) { $bitmap.Dispose() }
    }

    Write-Output "${width}x${height}  $($win.Title)  ->  $Output"
    exit 0
} catch {
    $Host.UI.WriteErrorLine($_.Exception.Message)
    exit 1
}
