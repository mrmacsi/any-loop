package listener

import (
	"context"
	"os"
	"path/filepath"
	"strconv"

	"github.com/mrmacsi/any-loop/internal/jsonx"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOwners(t *testing.T) {
	cases := []struct {
		env, chat string
		want      []string
	}{
		{"", "111", []string{"111"}},                   // private chat: the chat is the owner
		{"", "-100222", nil},                           // group, no owner set: lock off
		{"333", "-100222", []string{"333"}},            // group with owner
		{" 333 , 444 ", "111", []string{"333", "444"}}, // env wins over the chat
		{"abc,-5", "111", []string{"111"}},             // junk ids ignored
	}
	for _, c := range cases {
		got := Owners(c.env, c.chat)
		if c.want == nil {
			if got != nil {
				t.Errorf("Owners(%q,%q) = %v, want nil", c.env, c.chat, got)
			}
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("Owners(%q,%q) = %v, want %v", c.env, c.chat, got, c.want)
		}
		for _, id := range c.want {
			if !got[id] {
				t.Errorf("Owners(%q,%q) missing %s", c.env, c.chat, id)
			}
		}
	}
}

func TestDescribeUser(t *testing.T) {
	got := describeUser(map[string]any{"id": float64(42), "first_name": "Eve", "username": "eve"})
	if got != "Eve (@eve, id 42)" {
		t.Errorf("describeUser = %q", got)
	}
	if got := describeUser(nil); got != "unknown sender" {
		t.Errorf("describeUser(nil) = %q", got)
	}
}

// addFrom queues a message from user `from` in chat `chat`.
func (b *fakeBot) addFrom(id, chat int, chatType string, from int, text string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.updates = append(b.updates, map[string]any{"update_id": id, "message": map[string]any{
		"message_id": id,
		"chat":       map[string]any{"id": chat, "type": chatType},
		"from":       map[string]any{"id": from, "first_name": "Someone"},
		"text":       text,
	}})
}

func ownerListener(t *testing.T, bot *fakeBot, chat, ownerEnv string) (Listener, func() []string) {
	srv := httptest.NewServer(bot)
	t.Cleanup(srv.Close)
	l, store := machineListener(t, srv.URL, "", 0)
	l.ChatID = chat
	l.Owners = Owners(ownerEnv, chat)
	return l, func() []string { return unreadTexts(t, store) }
}

func TestOwnerLockPrivateChat(t *testing.T) {
	bot := &fakeBot{}
	l, unread := ownerListener(t, bot, "111", "")
	bot.addFrom(1, 111, "private", 111, "owner task")
	bot.addFrom(2, 999, "private", 999, "let me in") // stranger, own chat
	bot.addFrom(3, 999, "private", 999, "again")     // no second alert
	if n := l.PollOnce(context.Background()); n != 1 {
		t.Fatalf("PollOnce wrote %d messages, want 1", n)
	}
	if got := unread(); strings.Join(got, "|") != "owner task" {
		t.Fatalf("unread = %q, want [owner task]", got)
	}
	if len(bot.sent) != 1 {
		t.Fatalf("sent %q, want exactly one alert", bot.sent)
	}
	if bot.chats[0] != "111" {
		t.Errorf("alert went to chat %q: it must go to the owner, never the stranger", bot.chats[0])
	}
	if !strings.Contains(bot.sent[0], "id 999") || !strings.Contains(bot.sent[0], "let me in") {
		t.Errorf("alert does not name the stranger and message: %q", bot.sent[0])
	}

	// A later batch from the same stranger stays quiet (rate limit on disk).
	bot.addFrom(4, 999, "private", 999, "hello?")
	l.PollOnce(context.Background())
	if len(bot.sent) != 1 {
		t.Errorf("second batch alerted again: %q", bot.sent)
	}
}

func TestOwnerLockGroupChat(t *testing.T) {
	bot := &fakeBot{}
	l, unread := ownerListener(t, bot, "-100", "111")
	bot.addFrom(1, -100, "group", 111, "owner task")
	bot.addFrom(2, -100, "group", 555, "group member task")
	l.PollOnce(context.Background())
	if got := unread(); strings.Join(got, "|") != "owner task" {
		t.Fatalf("unread = %q, want [owner task]", got)
	}
	if len(bot.sent) != 1 || bot.chats[0] != "-100" {
		t.Fatalf("want one alert in the group, got %q to %q", bot.sent, bot.chats)
	}
}

func TestOwnerLockOffInGroupWithoutOwner(t *testing.T) {
	bot := &fakeBot{}
	l, unread := ownerListener(t, bot, "-100", "")
	bot.addFrom(1, -100, "group", 111, "a")
	bot.addFrom(2, -100, "group", 555, "b")
	l.PollOnce(context.Background())
	if got := unread(); len(got) != 2 {
		t.Fatalf("lock off keeps the old behaviour, unread = %q", got)
	}
	if len(bot.sent) != 0 {
		t.Fatalf("no alerts expected, got %q", bot.sent)
	}
}

func TestOwnerLockIgnoresStrangerPollVote(t *testing.T) {
	bot := &fakeBot{}
	l, unread := ownerListener(t, bot, "111", "")
	bot.mu.Lock()
	bot.updates = append(bot.updates, map[string]any{"update_id": 1, "poll_answer": map[string]any{
		"poll_id": "p1", "user": map[string]any{"id": 999}, "option_ids": []any{0},
	}})
	bot.mu.Unlock()
	if n := l.PollOnce(context.Background()); n != 0 {
		t.Fatalf("stranger vote wrote %d messages", n)
	}
	if got := unread(); len(got) != 0 {
		t.Fatalf("unread = %q", got)
	}
}

func TestStatusCardCommand(t *testing.T) {
	bot := &fakeBot{}
	l, unread := ownerListener(t, bot, "111", "")
	calls := 0
	l.StatusCard = func() string { calls++; return "Status of test" }
	bot.addFrom(1, 111, "private", 111, "@status")
	bot.addFrom(2, 111, "private", 111, "@Status?")
	bot.addFrom(3, 111, "private", 111, "what is the @status of x") // a sentence, not the command
	l.PollOnce(context.Background())
	if calls != 2 || len(bot.sent) != 2 || bot.sent[0] != "Status of test" {
		t.Fatalf("calls=%d sent=%q", calls, bot.sent)
	}
	if got := unread(); strings.Join(got, "|") != "what is the @status of x" {
		t.Errorf("unread = %q: only the sentence goes to the agent", got)
	}
	if _, route := Route("@status", "", "alpha"); route != RouteAll {
		t.Errorf("@status should reach every machine, got %s", route)
	}
}

func TestButtonAnswer(t *testing.T) {
	bot := &fakeBot{}
	l, unread := ownerListener(t, bot, "111", "")
	statePath := filepath.Join(l.Layout.RuntimeDir(), "poll_state.json")
	os.MkdirAll(filepath.Dir(statePath), 0o755)
	os.WriteFile(statePath, []byte(`{"btn-abc123":{"kind":"buttons","question_id":"q7","text":"Q7. Left or right?","keys":["a","b"],"labels":["left","right"],"answered":false}}`), 0o644)
	// The question is open in the channel; the answer must remove it.
	if err := l.Store.Mutate(func(d *jsonx.Object) error {
		d.Set("questions_for_user", []any{jsonx.NewObject().Set("id", "q7").Set("question", "Left or right?")})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	tap := func(id, from int, data string) {
		bot.mu.Lock()
		bot.updates = append(bot.updates, map[string]any{"update_id": id, "callback_query": map[string]any{
			"id": "cb" + strconv.Itoa(id), "from": map[string]any{"id": from}, "data": data,
			"message": map[string]any{"message_id": 55, "chat": map[string]any{"id": 111}},
		}})
		bot.mu.Unlock()
	}
	tap(1, 999, "ans:abc123:0") // a stranger's tap
	tap(2, 111, "ans:abc123:1") // the owner picks b
	tap(3, 111, "ans:abc123:0") // a second tap: already answered
	if n := l.PollOnce(context.Background()); n != 1 {
		t.Fatalf("PollOnce wrote %d, want 1", n)
	}
	if got := unread(); strings.Join(got, "|") != "Qq7: b  (right)" {
		t.Errorf("unread = %q", got)
	}
	doc, _ := l.Store.Read()
	if qs := doc.Array("questions_for_user"); len(qs) != 0 {
		t.Errorf("question still open: %v", qs)
	}
	calls := strings.Join(bot.calls, "\n")
	for _, want := range []string{
		"answerCallbackQuery callback_query_id=cb1\n",                     // stranger: silent ack
		"answerCallbackQuery callback_query_id=cb2 text=Got it: b) right", // owner
		"editMessageText chat_id=111 disable_web_page_preview=true message_id=55 text=Q7. Left or right?\n\nAnswered: b) right",
		"answerCallbackQuery callback_query_id=cb3 text=Already answered: b",
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing call %q in:\n%s", want, calls)
		}
	}
}
