//go:build windows

package proc

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

const createNoWindow = 0x08000000

var getConsoleWindow = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow")

// HasConsole reports whether this process is attached to a console window.
func HasConsole() bool {
	h, _, _ := getConsoleWindow.Call()
	return h != 0
}

// Hide makes cmd start without a console window when this process has none.
func Hide(cmd *exec.Cmd) *exec.Cmd {
	if HasConsole() {
		return cmd
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
	return cmd
}
