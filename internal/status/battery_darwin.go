package status

import "os/exec"

// ReadBattery reads the battery with pmset.
func ReadBattery() Battery {
	out, err := exec.Command("pmset", "-g", "batt").Output()
	if err != nil {
		return Battery{}
	}
	return ParsePmset(string(out))
}
