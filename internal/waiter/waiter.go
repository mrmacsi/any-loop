// Package waiter records whether an agent is waiting for messages, so a
// message can never sit unanswered just because the agent forgot to start
// waiting again.
//
// poll:run marks the start and end of every wait in runtime/poller-<channel>.json.
// The Stop hook (hook:stop) refuses to let the agent go idle while the loop is
// open and nothing is waiting, and the listener tells the owner when a
// message stays unread with nobody waiting.
package waiter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Mark is one wait: who waits and how it ended.
type Mark struct {
	PID     int   `json:"pid"`
	Started int64 `json:"started"`
	Ended   int64 `json:"ended,omitempty"`
	Code    int   `json:"code"`
}

// CloseCode is poll:run's exit code for @close: the loop ended on purpose.
const CloseCode = 4

// File is the wait marker for one channel file.
func File(runtimeDir, channelPath string) string {
	base := strings.TrimSuffix(filepath.Base(channelPath), filepath.Ext(channelPath))
	if base == "" || base == "." {
		base = "tether"
	}
	return filepath.Join(runtimeDir, "poller-"+base+".json")
}

// Start records that this process is waiting and returns the call that
// records how the wait ended.
func Start(file string) func(code int) {
	m := Mark{PID: os.Getpid(), Started: time.Now().Unix()}
	write(file, m)
	return func(code int) {
		m.Ended, m.Code = time.Now().Unix(), code
		write(file, m)
	}
}

// Read loads the marker; ok is false when no wait was ever recorded.
func Read(file string) (Mark, bool) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return Mark{}, false
	}
	var m Mark
	if json.Unmarshal(raw, &m) != nil || m.Started == 0 {
		return Mark{}, false
	}
	return m, true
}

// Waiting reports whether a wait is in progress: started, not ended, and its
// process is still alive (a killed poll:run never records its end).
func (m Mark) Waiting(alive func(pid int) bool) bool {
	return m.Started > 0 && m.Ended == 0 && alive(m.PID)
}

func write(file string, m Mark) {
	raw, _ := json.Marshal(m)
	os.MkdirAll(filepath.Dir(file), 0o775)
	tmp := file + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) == nil {
		os.Rename(tmp, file)
	}
}

// Open says whether the loop should still be waiting after the last wait
// (check Waiting first): false when it was closed (@close, or system:stop
// after it) or ended long ago (this is not a running loop). A wait that was
// killed never recorded its end and counts as ended when it started.
func Open(m Mark, stoppedAt time.Time, now time.Time, staleAfter time.Duration) bool {
	if m.Ended != 0 && m.Code == CloseCode {
		return false
	}
	end := m.Ended
	if end == 0 {
		end = m.Started
	}
	ended := time.Unix(end, 0)
	if !stoppedAt.IsZero() && !stoppedAt.Before(ended) {
		return false
	}
	return now.Sub(ended) < staleAfter
}
