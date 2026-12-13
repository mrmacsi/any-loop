package listener

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mrmacsi/any-loop/internal/jsonx"
)

func TestUnansweredNoteOncePerMessage(t *testing.T) {
	bot := &fakeBot{}
	srv := httptest.NewServer(bot)
	defer srv.Close()
	l, store := machineListener(t, srv.URL, "", 0)
	if err := store.AppendMessage("m1", "hello?", "", "human"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()

	// Fresh message: nothing yet.
	if l.CheckUnanswered(context.Background(), false, now) {
		t.Fatal("fresh message should not alert")
	}
	later := now.Add(UnansweredAfter + time.Minute)
	// Someone is waiting: no note.
	if l.CheckUnanswered(context.Background(), true, later) {
		t.Fatal("waiting agent should not alert")
	}
	if !l.CheckUnanswered(context.Background(), false, later) {
		t.Fatal("overdue message with nobody waiting should alert")
	}
	if l.CheckUnanswered(context.Background(), false, later.Add(time.Minute)) {
		t.Fatal("alerted twice for one message")
	}
	if len(bot.sent) != 1 || !strings.Contains(bot.sent[0], "hasn't been picked up") || !strings.Contains(bot.sent[0], "continue") {
		t.Fatalf("sent = %q", bot.sent)
	}

	// Read messages never alert.
	store.Mutate(func(d *jsonx.Object) error {
		for _, m := range d.Array("user_communications") {
			if o, ok := m.(*jsonx.Object); ok {
				o.Set("read", true)
			}
		}
		return nil
	})
	store.AppendMessage("m2", "again", "", "human")
	if l.CheckUnanswered(context.Background(), false, later.Add(2*UnansweredAfter)) == false {
		t.Fatal("new overdue message should alert")
	}
	if len(bot.sent) != 2 {
		t.Fatalf("sent = %q", bot.sent)
	}
}

func TestUnansweredTextNamesMachine(t *testing.T) {
	at := time.Date(2026, 12, 13, 22, 56, 0, 0, time.Local)
	if s := UnansweredText("mac", at); !strings.Contains(s, "22:56") || !strings.Contains(s, "on mac") {
		t.Fatalf("text = %q", s)
	}
}
