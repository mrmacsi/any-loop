//go:build !darwin && !windows

package status

import (
	"os"
	"path/filepath"
)

// ReadBattery reads the first /sys/class/power_supply/BAT* battery.
func ReadBattery() Battery {
	dirs, _ := filepath.Glob("/sys/class/power_supply/BAT*")
	for _, d := range dirs {
		capacity, err := os.ReadFile(filepath.Join(d, "capacity"))
		if err != nil {
			continue
		}
		state, _ := os.ReadFile(filepath.Join(d, "status"))
		return ParseLinuxBattery(string(capacity), string(state))
	}
	return Battery{}
}
