//go:build windows

package commands

import (
	"os/exec"
	"syscall"
)

// hiddenConsole gives cmd a console of its own that is never shown, in a
// new process group, so it keeps running after tether exits.
func hiddenConsole(cmd *exec.Cmd) {
	const createNoWindow, createNewProcessGroup = 0x08000000, 0x00000200
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow | createNewProcessGroup}
}
