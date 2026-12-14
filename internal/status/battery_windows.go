package status

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var getSystemPowerStatus = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemPowerStatus")

// ReadBattery asks Windows directly (GetSystemPowerStatus): no PowerShell.
func ReadBattery() Battery {
	var s struct {
		ACLineStatus, BatteryFlag, BatteryLifePercent, SystemStatusFlag byte
		BatteryLifeTime, BatteryFullLifeTime                            uint32
	}
	if r, _, _ := getSystemPowerStatus.Call(uintptr(unsafe.Pointer(&s))); r == 0 {
		return Battery{}
	}
	return WindowsPowerStatus(s.ACLineStatus, s.BatteryFlag, s.BatteryLifePercent)
}
