# CI test for Capture-Window.ps1 on a real Windows desktop. Starts a few
# programs, captures them each way the README lists, and checks every PNG
# (size matches, not one flat colour). Exit 1 on any failure.
$ErrorActionPreference = 'Stop'
$script = Join-Path $PSScriptRoot 'Capture-Window.ps1'
$out = Join-Path $env:RUNNER_TEMP 'captures'
New-Item -ItemType Directory -Force -Path $out | Out-Null
Add-Type -AssemblyName System.Drawing
$failures = 0

function Check-Png([string]$path, [string]$label) {
    if (-not (Test-Path $path)) { Write-Host "FAIL $label`: no file $path"; $script:failures++; return }
    $img = [System.Drawing.Bitmap]::FromFile($path)
    try {
        $colours = @{}
        for ($x = 0; $x -lt $img.Width; $x += [Math]::Max(1, [int]($img.Width / 20))) {
            for ($y = 0; $y -lt $img.Height; $y += [Math]::Max(1, [int]($img.Height / 20))) {
                $colours[$img.GetPixel($x, $y).ToArgb()] = 1
            }
        }
        Write-Host ("     {0}: {1}x{2}, {3} distinct sampled colours" -f $label, $img.Width, $img.Height, $colours.Count)
        if ($img.Width -lt 50 -or $img.Height -lt 50 -or $colours.Count -lt 2) {
            Write-Host "FAIL $label`: image looks empty"; $script:failures++
        }
    } finally { $img.Dispose() }
}

function Run-Case([string]$label, [string[]]$argv, [int]$wantExit, [string]$wantText) {
    Write-Host "== [$script:Shell] $label :  .\Capture-Window.ps1 $($argv -join ' ')"
    $text = & $script:Shell -NoProfile -ExecutionPolicy Bypass -File $script @argv 2>&1 | Out-String
    $code = $LASTEXITCODE
    Write-Host $text.TrimEnd()
    if ($code -ne $wantExit) { Write-Host "FAIL $label`: exit $code, want $wantExit"; $script:failures++ }
    if ($wantText -and $text -notmatch [regex]::Escape($wantText)) { Write-Host "FAIL $label`: output lacks '$wantText'"; $script:failures++ }
    if ($text -match 'Exception|at line:|ScriptStackTrace') { Write-Host "FAIL $label`: looks like a crash"; $script:failures++ }
    return $text
}

# The newer Store Notepad hands over to another process, so find the one
# that owns the window instead of trusting the started process id.
function NotepadProc { Get-Process notepad -ErrorAction SilentlyContinue | Where-Object MainWindowHandle -ne 0 | Select-Object -First 1 }
Start-Process notepad
Start-Process msedge -ArgumentList '--no-first-run', '--new-window', 'about:blank'
Start-Sleep -Seconds 6

# Windows PowerShell 5.1 and PowerShell 7 both run it.
foreach ($Shell in 'pwsh', 'powershell') {
    Run-Case 'list' @('-List') 0 'notepad' | Out-Null
    Run-Case 'no arguments' @() 0 'Usage:' | Out-Null

    Run-Case 'alias (edge -> msedge)' @('edge', "$out\$Shell-alias.png") 0 'alias.png' | Out-Null
    Check-Png "$out\$Shell-alias.png" 'alias'

    Run-Case 'name with .exe' @('notepad.exe', "$out\$Shell-exe.png") 0 'exe.png' | Out-Null
    Check-Png "$out\$Shell-exe.png" 'name.exe'

    $title = (NotepadProc).MainWindowTitle
    $fragment = $title.Substring(0, [Math]::Min(8, $title.Length)).ToUpperInvariant()
    Run-Case "title fragment ('$fragment' of '$title')" @($fragment, "$out\$Shell-title.png") 0 'title.png' | Out-Null
    Check-Png "$out\$Shell-title.png" 'title'

    Run-Case 'default path (Pictures)' @('notepad') 0 'notepad-' | Out-Null
    $latest = Get-ChildItem ([Environment]::GetFolderPath('MyPictures')) -Filter 'notepad-*.png' | Sort-Object LastWriteTime | Select-Object -Last 1
    if ($latest -and $latest.Name -match '^notepad-\d{8}-\d{6}\.png$') { Check-Png $latest.FullName 'default path' } else { Write-Host 'FAIL default path: no Pictures\notepad-yyyyMMdd-HHmmss.png'; $failures++ }

    # Minimised: must be restored and still captured.
    if (-not ('T.W' -as [type])) { Add-Type -Namespace T -Name W -MemberDefinition '[DllImport("user32.dll")] public static extern bool ShowWindow(System.IntPtr h, int c); [DllImport("user32.dll")] public static extern bool IsIconic(System.IntPtr h);' }
    [void][T.W]::ShowWindow((NotepadProc).MainWindowHandle, 6) # SW_MINIMIZE
    Start-Sleep -Milliseconds 500
    Write-Host "     notepad minimised: $([T.W]::IsIconic((NotepadProc).MainWindowHandle))"
    Run-Case 'minimised window' @('notepad', "$out\$Shell-min.png") 0 'min.png' | Out-Null
    Check-Png "$out\$Shell-min.png" 'minimised'

    Run-Case 'not running' @('nosuchapp123') 1 "No open window found for 'nosuchapp123'. Run with -List to see what is open." | Out-Null

}

Get-Process notepad -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
Get-Process msedge -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
Write-Host "failures: $failures"
exit [int]($failures -gt 0)
