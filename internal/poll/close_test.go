package poll

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/jsonx"
)

func closeService(t *testing.T) Service {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tether.json")
	if _, err := channel.Ensure(path); err != nil {
		t.Fatal(err)
	}
	return Service{Store: channel.Store{Path: path}, RemindEvery: time.Hour, Anchor: func() string { return "" }}
}

// addClose puts a read @close from the human, received at `at`.
func addClose(t *testing.T, s Service, id string, at time.Time) {
	t.Helper()
	s.Store.Mutate(func(d *jsonx.Object) error {
		msgs, _ := d.Get("user_communications")
		list, _ := msgs.([]any)
		list = append(list, jsonx.NewObject().
			Set("id", id).Set("text", "@close").Set("author", "human").
			Set("received_at", channel.Timestamp(at)).Set("read", true))
		d.Set("user_communications", list)
		return nil
	})
}

func mutate(s Service, fn func(d *jsonx.Object)) {
	s.Store.Mutate(func(d *jsonx.Object) error { fn(d); return nil })
}

func closes(t *testing.T, s Service) bool {
	t.Helper()
	r, ok := s.closeIfReady(1)
	if ok && r.Code != 4 {
		t.Fatalf("close_now with exit %d", r.Code)
	}
	return ok
}

func TestOldCloseDoesNotEndNewSession(t *testing.T) {
	s := closeService(t)
	addClose(t, s, "old", time.Now().Add(-time.Hour))
	mutate(s, channel.StartSession)
	if closes(t, s) {
		t.Fatal("an @close from the previous session closed the new loop")
	}
}

func TestCloseAfterStartFires(t *testing.T) {
	s := closeService(t)
	mutate(s, channel.StartSession)
	addClose(t, s, "new", time.Now().Add(time.Second))
	if !closes(t, s) {
		t.Fatal("@close sent in this session did not close")
	}
}

func TestCloseWaitsForPendingTasks(t *testing.T) {
	s := closeService(t)
	mutate(s, channel.StartSession)
	addClose(t, s, "new", time.Now().Add(time.Second))
	mutate(s, func(d *jsonx.Object) {
		d.Set("tasks", []any{jsonx.NewObject().Set("id", "t-1").Set("description", "x").Set("status", "pending")})
	})
	if closes(t, s) {
		t.Fatal("closed with a pending task")
	}
	mutate(s, func(d *jsonx.Object) { d.Set("tasks", []any{}) })
	if !closes(t, s) {
		t.Fatal("did not close once the queue was empty")
	}
}

func TestStopThenStartDisarmsUnconsumedClose(t *testing.T) {
	s := closeService(t)
	mutate(s, channel.StartSession)
	addClose(t, s, "queued", time.Now().Add(time.Second))
	// Work was still queued, so the loop never closed; the human stops it.
	mutate(s, func(d *jsonx.Object) { channel.DisarmClose(d, "disarmed_at_stop") })
	time.Sleep(1100 * time.Millisecond) // the next session starts later
	mutate(s, channel.StartSession)
	if closes(t, s) {
		t.Fatal("an @close from before system:stop closed the next session")
	}
	doc, _ := s.Store.Read()
	if r := doc.Object("close_request"); r == nil || r.String("reason") != "disarmed_at_stop" {
		t.Errorf("close_request = %v", r)
	}
	// A NEW @close still re-arms.
	addClose(t, s, "fresh", time.Now().Add(time.Second))
	if !closes(t, s) {
		t.Fatal("a new @close no longer closes")
	}
}

// Defence in depth: even without a disarm stamp, an @close received before
// the session started is ignored.
func TestCloseBeforeSessionStartIgnoredWithoutStamp(t *testing.T) {
	s := closeService(t)
	mutate(s, func(d *jsonx.Object) { d.Set("session_started_at", channel.Timestamp(time.Now())) })
	addClose(t, s, "early", time.Now().Add(-time.Minute))
	if closes(t, s) {
		t.Fatal("an @close older than the session start closed it")
	}
}
