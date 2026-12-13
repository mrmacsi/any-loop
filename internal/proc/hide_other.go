//go:build !windows

package proc

import "os/exec"

// HasConsole is always true outside Windows: no windows to hide.
func HasConsole() bool { return true }

// Hide is a no-op outside Windows.
func Hide(cmd *exec.Cmd) *exec.Cmd { return cmd }
