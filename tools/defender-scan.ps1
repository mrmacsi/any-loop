# Scans a folder with Microsoft Defender's own command-line scanner and fails
# when it flags anything, so a release that Defender would quarantine is never
# published. Usage: ./tools/defender-scan.ps1 <folder>
param([Parameter(Mandatory)] [string] $Path)
$ErrorActionPreference = 'Stop'
$mp = Join-Path $env:ProgramFiles 'Windows Defender\MpCmdRun.exe'
if (-not (Test-Path $mp)) { throw "Microsoft Defender is not installed here ($mp)" }
Get-MpComputerStatus | Format-List AMServiceEnabled, AntivirusEnabled, RealTimeProtectionEnabled, AntivirusSignatureVersion
& $mp -SignatureUpdate | Out-Host
$full = (Resolve-Path $Path).Path
& $mp -Scan -ScanType 3 -File $full -DisableRemediation | Out-Host
$code = $LASTEXITCODE
switch ($code) {
  0 { Write-Host "Defender: no threats in $full" }
  2 { Get-MpThreatDetection | Format-List | Out-Host; throw "Defender flagged the build in $full" }
  default { throw "Defender scan did not complete (exit $code)" }
}
