package waiter

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStartAndEndAreRecorded(t *testing.T) {
	file := File(t.TempDir(), "/x/tether.json")
	if filepath.Base(file) != "poller-tether.json" {
		t.Fatalf("file = %s", file)
	}
	if _, ok := Read(file); ok {
		t.Fatal("no marker yet")
	}
	done := Start(file)
	m, ok := Read(file)
	if !ok || m.PID != os.Getpid() || m.Ended != 0 {
		t.Fatalf("started = %+v %v", m, ok)
	}
	if !m.Waiting(Alive) {
		t.Fatal("this process is waiting")
	}
	done(0)
	m, _ = Read(file)
	if m.Ended == 0 || m.Waiting(Alive) {
		t.Fatalf("ended = %+v", m)
	}
}

func TestKilledWaitIsNotWaiting(t *testing.T) {
	m := Mark{PID: 999999, Started: 1}
	if m.Waiting(func(int) bool { return false }) {
		t.Fatal("dead process counts as waiting")
	}
	if !m.Waiting(func(int) bool { return true }) {
		t.Fatal("live process should count")
	}
}

func TestAliveSeesThisProcess(t *testing.T) {
	if !Alive(os.Getpid()) {
		t.Fatal("own pid not alive")
	}
	if Alive(0) || Alive(-1) {
		t.Fatal("bad pids alive")
	}
}

func TestOpen(t *testing.T) {
	now := time.Unix(100000, 0)
	ended := now.Add(-time.Hour).Unix()
	cases := []struct {
		name    string
		m       Mark
		stopped time.Time
		want    bool
	}{
		{"ended with a message: loop goes on", Mark{Started: 1, Ended: ended}, time.Time{}, true},
		{"killed wait (no end recorded)", Mark{Started: ended}, time.Time{}, true},
		{"killed long ago", Mark{Started: now.Add(-13 * time.Hour).Unix()}, time.Time{}, false},
		{"@close", Mark{Started: 1, Ended: ended, Code: CloseCode}, time.Time{}, false},
		{"system:stop after the wait", Mark{Started: 1, Ended: ended}, now.Add(-time.Minute), false},
		{"system:stop before the wait", Mark{Started: 1, Ended: ended}, now.Add(-2 * time.Hour), true},
		{"long ago", Mark{Started: 1, Ended: now.Add(-13 * time.Hour).Unix()}, time.Time{}, false},
	}
	for _, c := range cases {
		if got := Open(c.m, c.stopped, now, 12*time.Hour); got != c.want {
			t.Errorf("%s: Open = %v, want %v", c.name, got, c.want)
		}
	}
}
