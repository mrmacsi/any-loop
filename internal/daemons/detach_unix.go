//go:build !windows

package daemons

import (
	"os"
	"os/exec"
	"syscall"
)

// detach starts the child in its own session, so it survives the agent's
// terminal closing.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func terminate(p *os.Process) error { return p.Signal(syscall.SIGTERM) }
