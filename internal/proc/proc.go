// Package proc starts helper programs without popping up windows.
//
// On Windows a console program started by a process that has no console of
// its own (the background listener, its watchdog) gets a brand-new console
// window. Closing that window kills the program, the watchdog starts it
// again, and a new window appears. Hide prevents that window; it changes
// nothing when this process has a console (the child shares it) or on other
// systems.
package proc

import "os/exec"

// Command is exec.Command with Hide applied.
func Command(name string, args ...string) *exec.Cmd {
	return Hide(exec.Command(name, args...))
}
