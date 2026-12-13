package listener

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

// The watchdog keeps the listener running: system:listen starts the real
// listener as a child process and starts it again whenever it exits on its
// own (a crash, a panic, a killed process). A deliberate system:stop leaves
// a stop file first, so the watchdog knows to stay down.

// StableAfter is how long a listener must run for its crash streak to reset.
const StableAfter = 10 * time.Minute

// ChildEnv marks the child process: it runs the listener itself instead of
// another watchdog.
const ChildEnv = "TETHER_LISTEN_CHILD"

// Watchdog restarts one listener process.
type Watchdog struct {
	Spawn    func() *exec.Cmd         // a fresh, unstarted child command
	StopFile string                   // written by system:stop
	Notify   func(string)             // tells the owner (best effort)
	Log      func(string)             //
	Done     <-chan struct{}          // closed when the watchdog itself must stop
	Sleep    func(time.Duration) bool // waits; false when Done closed first
	Now      func() time.Time         //
	Backoff  func(crashes int) time.Duration
}

// StopFileFor is the stop file of one role's listener.
func StopFileFor(runtimeDir, role string) string {
	if role != "coach" {
		role = "coder"
	}
	return filepath.Join(runtimeDir, "listener-"+role+".stop")
}

// MarkStopped records that the listener is being stopped on purpose.
func MarkStopped(runtimeDir, role string) {
	path := StopFileFor(runtimeDir, role)
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(time.Now().UTC().Format(time.RFC3339Nano)), 0o644)
}

// stoppedSince reports whether a stop was requested at or after t.
func (w Watchdog) stoppedSince(t time.Time) bool {
	info, err := os.Stat(w.StopFile)
	return err == nil && !info.ModTime().Before(t)
}

// DefaultBackoff waits longer after each crash in a row: 2s, 5s, 15s, 30s,
// then one minute.
func DefaultBackoff(crashes int) time.Duration {
	steps := []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second}
	if crashes >= 1 && crashes <= len(steps) {
		return steps[crashes-1]
	}
	return time.Minute
}

// CrashAlertAt is the crash count (in a row) that sends a second alert.
const CrashAlertAt = 5

// Run supervises the child until Done closes or a stop is requested.
func (w Watchdog) Run() {
	crashes := 0
	for {
		started := w.Now()
		cmd := w.Spawn()
		err := cmd.Start()
		if err == nil {
			w.Log(fmt.Sprintf("Watchdog: listener started (PID %d).", cmd.Process.Pid))
			exited := make(chan error, 1)
			go func() { exited <- cmd.Wait() }()
			select {
			case <-w.Done:
				stopChild(cmd, exited)
				w.Log("Watchdog: stopped.")
				return
			case err = <-exited:
			}
		}
		if w.stoppedSince(started) {
			w.Log("Watchdog: listener stopped by system:stop; not restarting.")
			return
		}
		ran := w.Now().Sub(started)
		if ran >= StableAfter {
			crashes = 0
		}
		crashes++
		wait := w.Backoff(crashes)
		why := exitText(err)
		w.Log(fmt.Sprintf("Watchdog: listener exited (%s) after %s; restart #%d in %s.", why, ran.Round(time.Second), crashes, wait))
		switch crashes {
		case 1:
			w.Notify(fmt.Sprintf("The listener stopped unexpectedly (%s). Restarting it automatically.", why))
		case CrashAlertAt:
			w.Notify(fmt.Sprintf("The listener keeps crashing (%d times in a row, last: %s). Still retrying every minute. Details: tether/logs/listen.out.log", crashes, why))
		}
		if !w.Sleep(wait) || w.stoppedSince(started) {
			w.Log("Watchdog: stopped.")
			return
		}
	}
}

// stopChild ends the child: Ctrl+C first where that exists, then a kill.
func stopChild(cmd *exec.Cmd, exited <-chan error) {
	if runtime.GOOS != "windows" {
		cmd.Process.Signal(os.Interrupt)
		select {
		case <-exited:
			return
		case <-time.After(3 * time.Second):
		}
	}
	cmd.Process.Kill()
	<-exited
}

func exitText(err error) string {
	if err == nil {
		return "exit 0"
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ProcessState.String()
	}
	return err.Error()
}
