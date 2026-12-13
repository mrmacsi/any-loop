package listener

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/channel"
)

// UnansweredAfter is how long a message may stay unread, with no agent
// waiting for messages, before the owner is told.
const UnansweredAfter = 10 * time.Minute

// CheckUnanswered tells the owner, once per message, when their oldest unread
// message is older than UnansweredAfter and nothing is waiting for messages,
// so they are never left wondering why there is no reply. It reports whether
// it sent the note.
func (l Listener) CheckUnanswered(ctx context.Context, waiting bool, now time.Time) bool {
	if waiting || l.Role == "coach" {
		return false
	}
	doc, err := l.Store.Read()
	if err != nil {
		return false
	}
	m, at := OverdueMessage(channel.Unread(doc), now)
	if m == nil {
		return false
	}
	mark := filepath.Join(l.Layout.RuntimeDir(), "unanswered_alert.txt")
	id := m.String("id")
	if raw, err := os.ReadFile(mark); err == nil && strings.TrimSpace(string(raw)) == id {
		return false // already told about this one
	}
	os.MkdirAll(filepath.Dir(mark), 0o755)
	os.WriteFile(mark, []byte(id), 0o644)
	l.say(ctx, UnansweredText(l.Machine, at))
	l.Log("Told the owner message " + id + " is still unanswered (nothing waiting for messages).")
	return true
}

// OverdueMessage is the oldest unread human message older than
// UnansweredAfter, with the time it arrived.
func OverdueMessage(unread []channel.Message, now time.Time) (channel.Message, time.Time) {
	for _, m := range unread {
		if a := m.String("author"); a != "" && a != "human" {
			continue
		}
		at, err := time.Parse(time.RFC3339, m.String("received_at"))
		if err != nil || now.Sub(at) < UnansweredAfter {
			continue
		}
		return m, at
	}
	return nil, time.Time{}
}

// UnansweredText is the note to the owner.
func UnansweredText(machine string, at time.Time) string {
	who := "The agent"
	if machine != "" {
		who = "The agent on " + machine
	}
	return "Your message from " + at.Local().Format("15:04") + " hasn't been picked up yet. " +
		who + " isn't waiting for messages right now: it's either busy with a long step or it stopped. " +
		"It's saved and will be read next. If nothing happens soon, open Claude Code on that computer and type: continue"
}

// InContainer reports a listener running inside a container, where the
// agent's processes are not visible.
func InContainer() bool {
	_, err := os.Stat("/.dockerenv")
	return err == nil
}
