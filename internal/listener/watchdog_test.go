package listener

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestWatchdogHelper is the child process the watchdog tests spawn.
func TestWatchdogHelper(t *testing.T) {
	switch os.Getenv("WATCHDOG_HELPER") {
	case "":
		return
	case "crash":
		os.Exit(3)
	case "hang":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

func helper(mode string) func() *exec.Cmd {
	return func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestWatchdogHelper$")
		cmd.Env = append(os.Environ(), "WATCHDOG_HELPER="+mode)
		return cmd
	}
}

type recorder struct {
	mu     sync.Mutex
	alerts []string
	logs   []string
}

func (r *recorder) notify(s string) { r.mu.Lock(); r.alerts = append(r.alerts, s); r.mu.Unlock() }
func (r *recorder) log(s string)    { r.mu.Lock(); r.logs = append(r.logs, s); r.mu.Unlock() }

func TestWatchdogRestartsACrashedListener(t *testing.T) {
	rec := &recorder{}
	done := make(chan struct{})
	spawns := 0
	w := Watchdog{
		Spawn: func() *exec.Cmd {
			spawns++
			if spawns == CrashAlertAt+1 {
				close(done) // enough: stop after this round
			}
			return helper("crash")()
		},
		StopFile: filepath.Join(t.TempDir(), "listener-coder.stop"),
		Notify:   rec.notify,
		Log:      rec.log,
		Done:     done,
		Sleep: func(time.Duration) bool {
			select {
			case <-done:
				return false
			default:
				return true
			}
		},
		Now:     time.Now,
		Backoff: func(int) time.Duration { return 0 },
	}
	w.Run()
	if spawns != CrashAlertAt+1 {
		t.Errorf("spawned %d times, want %d", spawns, CrashAlertAt+1)
	}
	// One alert on the first crash, one more when it keeps crashing; no spam.
	if len(rec.alerts) != 2 {
		t.Fatalf("alerts = %q, want 2", rec.alerts)
	}
	if !strings.Contains(rec.alerts[0], "exit status 3") || !strings.Contains(rec.alerts[1], "keeps crashing") {
		t.Errorf("alerts = %q", rec.alerts)
	}
}

func TestWatchdogStaysDownAfterStop(t *testing.T) {
	rec := &recorder{}
	dir := t.TempDir()
	spawns := 0
	w := Watchdog{
		Spawn: func() *exec.Cmd {
			spawns++
			MarkStopped(dir, "coder") // system:stop ran while it was up
			return helper("crash")()
		},
		StopFile: StopFileFor(dir, "coder"),
		Notify:   rec.notify,
		Log:      rec.log,
		Done:     make(chan struct{}),
		Sleep:    func(time.Duration) bool { return true },
		Now:      time.Now,
		Backoff:  func(int) time.Duration { return 0 },
	}
	w.Run()
	if spawns != 1 || len(rec.alerts) != 0 {
		t.Errorf("after a stop: spawns=%d alerts=%q, want 1 and none", spawns, rec.alerts)
	}
}

func TestWatchdogStopsItsChild(t *testing.T) {
	rec := &recorder{}
	done := make(chan struct{})
	var child *exec.Cmd
	w := Watchdog{
		Spawn: func() *exec.Cmd {
			child = helper("hang")()
			go func() { time.Sleep(300 * time.Millisecond); close(done) }()
			return child
		},
		StopFile: filepath.Join(t.TempDir(), "x.stop"),
		Notify:   rec.notify,
		Log:      rec.log,
		Done:     done,
		Sleep:    func(time.Duration) bool { return true },
		Now:      time.Now,
		Backoff:  DefaultBackoff,
	}
	finished := make(chan struct{})
	go func() { w.Run(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("watchdog did not stop")
	}
	if child.ProcessState == nil {
		t.Error("child was not waited for: still running")
	}
	if len(rec.alerts) != 0 {
		t.Errorf("a requested stop must not alert: %q", rec.alerts)
	}
}

func TestDefaultBackoff(t *testing.T) {
	want := []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second, time.Minute, time.Minute}
	for i, w := range want {
		if got := DefaultBackoff(i + 1); got != w {
			t.Errorf("DefaultBackoff(%d) = %s, want %s", i+1, got, w)
		}
	}
}
