package status

import (
	"syscall"

	"github.com/mrmacsi/any-loop/internal/proc"
)

// ReadBattery reads Win32_Battery through PowerShell (hidden window).
func ReadBattery() Battery {
	cmd := proc.Command("powershell", "-NoProfile", "-NonInteractive", "-Command",
		`$b = Get-CimInstance Win32_Battery | Select-Object -First 1; if ($b) { "$($b.EstimatedChargeRemaining) $($b.BatteryStatus)" }`)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return Battery{}
	}
	return ParseWindowsBattery(string(out))
}
