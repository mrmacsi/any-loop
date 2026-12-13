//go:build !windows

package commands

import "os/exec"

// hiddenConsole only matters on Windows.
func hiddenConsole(cmd *exec.Cmd) {}
