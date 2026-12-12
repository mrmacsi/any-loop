# Install or update tether into a folder of the current project (default
# .\tether). Windows PowerShell. From your project root:
#
#   irm https://raw.githubusercontent.com/mrmacsi/any-loop/main/install.ps1 | iex
#
# Another folder name: $env:TETHER_FOLDER = "my-folder" before running it.
# Private repository: gh api repos/mrmacsi/any-loop/contents/install.ps1 -H "Accept: application/vnd.github.raw" | iex
# Updating keeps your channel, tasks, logs and settings; only the program and
# docs are replaced.
$ErrorActionPreference = 'Stop'

$dir = if ($env:TETHER_FOLDER) { $env:TETHER_FOLDER } else { 'tether' }
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
$url = "https://github.com/mrmacsi/any-loop/releases/latest/download/tether_windows_$arch.zip"

$tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("tether-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    Write-Host "Downloading $url"
    try {
        Invoke-WebRequest -Uri $url -OutFile (Join-Path $tmp 'tether.zip') -UseBasicParsing
    } catch {
        # Private repository: the GitHub CLI downloads with your login.
        if (-not (Get-Command gh -ErrorAction SilentlyContinue)) {
            throw "Download failed. If the repository is private, install the GitHub CLI and run 'gh auth login' first."
        }
        gh release download --repo mrmacsi/any-loop --pattern "tether_windows_$arch.zip" --dir $tmp --clobber
        if ($LASTEXITCODE -ne 0) { throw 'gh release download failed.' }
        Move-Item (Join-Path $tmp "tether_windows_$arch.zip") (Join-Path $tmp 'tether.zip')
    }
    Expand-Archive -Path (Join-Path $tmp 'tether.zip') -DestinationPath $tmp

    $exe = Join-Path $dir 'tether.exe'
    $updated = Test-Path $exe
    if ($updated) {
        Write-Host "Updating $dir (stopping its listener first)"
        & $exe system:stop *> $null
    }
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    # Program and docs only: tether.json, runtime\, logs\ and inbox\ stay as they are.
    Copy-Item (Join-Path $tmp 'tether\tether.exe') $exe -Force
    if (Test-Path (Join-Path $dir 'docs')) { Remove-Item -Recurse -Force (Join-Path $dir 'docs') }
    Copy-Item -Recurse (Join-Path $tmp 'tether\docs') (Join-Path $dir 'docs')
    foreach ($f in 'README.md', '.env.example', '.gitignore') {
        Copy-Item (Join-Path $tmp "tether\$f") (Join-Path $dir $f) -Force
    }

    Write-Host ''
    & $exe version
    if ($updated) {
        Write-Host "Updated. Start the listener again: $dir\tether system:start"
    } else {
        Write-Host "Installed into .\$dir. Next:"
        Write-Host "  1. Create .env here in the project root with TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID (template: $dir\.env.example)"
        Write-Host "  2. $dir\tether system:start"
        Write-Host "  3. Tell your agent: Read $dir/docs/boot.coder.md and do exactly what it says."
    }
} finally {
    Remove-Item -Recurse -Force $tmp
}
