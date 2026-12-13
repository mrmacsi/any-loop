package listener

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/paths"
	"github.com/mrmacsi/any-loop/internal/telegram"
)

func TestRoute(t *testing.T) {
	cases := []struct {
		text, replied, want, rest string
	}{
		{"@alpha fix the build", "", RouteMine, "fix the build"},
		{"@ALPHA: fix it", "", RouteMine, "fix it"},
		{"@beta fix the build", "", RouteOther, ""},
		{"fix the build", "", RouteUntagged, ""},
		{"ok do it", "[alpha] Which option?", RouteMine, ""},
		{"ok do it", "[beta] Which option?", RouteOther, ""},
		{"@tasks", "", RouteAll, ""},
		{"@close", "", RouteAll, ""},
		{"@supervisor what now?", "", RouteAll, ""},
		{"@macbook hi", "", RouteOther, ""}, // a different machine name, not a prefix match
		{"email me@alpha.com", "", RouteUntagged, ""},
		{"＠alpha full-width at sign", "", RouteMine, "full-width at sign"},
		{"run the tests @alpha please", "", RouteMine, "run the tests please"},
		{"run the tests @Alpha", "", RouteMine, "run the tests"},
		{"@beta and @alpha both do it", "", RouteMine, "@beta and both do it"},
		{"run it on @beta", "", RouteOther, ""},
		{"what are the @tasks", "", RouteAll, ""},
	}
	for _, c := range cases {
		rest, got := Route(c.text, c.replied, "alpha")
		if got != c.want {
			t.Errorf("Route(%q, %q) = %s, want %s", c.text, c.replied, got, c.want)
		}
		if c.rest != "" && rest != c.rest {
			t.Errorf("Route(%q) rest = %q, want %q", c.text, rest, c.rest)
		}
	}
}

func TestSettledOffset(t *testing.T) {
	now := time.Unix(10_000, 0)
	seen := map[int]int64{11: 9_000, 12: 9_100, 13: 9_990, 14: 9_000}
	// 13 is too fresh, so 14 waits behind it even though it is old.
	if got := SettledOffset(10, seen, now, 5*time.Minute); got != 12 {
		t.Errorf("settled = %d, want 12", got)
	}
	if got := SettledOffset(10, map[int]int64{}, now, time.Minute); got != 10 {
		t.Errorf("empty = %d, want 10", got)
	}
}

// fakeBot is one bot's server side: getUpdates confirms everything below
// the requested offset, like Telegram, and records what the bot sends.
type fakeBot struct {
	mu      sync.Mutex
	updates []map[string]any
	sent    []string
	chats   []string // chat_id of each sent message
	calls   []string // other methods: "method k=v k=v" (sorted keys)
}

func (b *fakeBot) add(id int, text, replied string) {
	msg := map[string]any{"message_id": id, "chat": map[string]any{"id": 42, "type": "private"}, "text": text}
	if replied != "" {
		msg["reply_to_message"] = map[string]any{"message_id": 1, "text": replied}
	}
	b.mu.Lock()
	b.updates = append(b.updates, map[string]any{"update_id": id, "message": msg})
	b.mu.Unlock()
}

func (b *fakeBot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/getUpdates"):
		offset, _ := strconv.Atoi(r.Form.Get("offset"))
		var keep []map[string]any
		for _, u := range b.updates {
			if u["update_id"].(int) >= offset {
				keep = append(keep, u)
			}
		}
		b.updates = keep // confirmed updates are gone for every reader
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": keep})
	case strings.HasSuffix(r.URL.Path, "/sendMessage"):
		b.sent = append(b.sent, r.Form.Get("text"))
		b.chats = append(b.chats, r.Form.Get("chat_id"))
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 99}})
	default:
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		var keys []string
		for k := range r.Form {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		line := method
		for _, k := range keys {
			line += " " + k + "=" + r.Form.Get(k)
		}
		b.calls = append(b.calls, line)
		json.NewEncoder(w).Encode(map[string]any{"ok": true})
	}
}

func machineListener(t *testing.T, url, machine string, hold time.Duration) (Listener, channel.Store) {
	dir := t.TempDir()
	store := channel.Store{Path: filepath.Join(dir, "tether.json")}
	if _, err := channel.Ensure(store.Path); err != nil {
		t.Fatal(err)
	}
	return Listener{
		Client:     telegram.Client{Token: "T", BaseURL: url, Tag: machine},
		ChatID:     "42",
		Role:       "coder",
		Store:      store,
		Layout:     paths.Layout{Root: dir, CodeDir: dir, StateDir: dir},
		OffsetFile: filepath.Join(dir, "offset.txt"),
		Log:        func(string) {},
		Env:        func(string) (string, bool) { return "", false },
		Machine:    machine,
		HoldFor:    hold,
	}, store
}

func unreadTexts(t *testing.T, s channel.Store) []string {
	doc, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range channel.Unread(doc) {
		out = append(out, m.String("text"))
	}
	return out
}

func TestTwoMachinesShareOneBot(t *testing.T) {
	bot := &fakeBot{}
	srv := httptest.NewServer(bot)
	defer srv.Close()
	alpha, alphaStore := machineListener(t, srv.URL, "alpha", time.Hour)
	beta, betaStore := machineListener(t, srv.URL, "beta", time.Hour)

	bot.add(1, "@alpha build the app", "")
	bot.add(2, "@beta open notepad", "")
	bot.add(3, "hello?", "")
	bot.add(4, "yes", "[beta] Shall I?")

	ctx := context.Background()
	alpha.PollOnce(ctx)
	beta.PollOnce(ctx)
	alpha.PollOnce(ctx) // a second read must not take anything twice
	beta.PollOnce(ctx)

	if got := unreadTexts(t, alphaStore); strings.Join(got, "|") != "build the app" {
		t.Errorf("alpha took %q", got)
	}
	// A reply to a [beta] message goes to beta, with the usual reply context.
	if got := unreadTexts(t, betaStore); len(got) != 2 || got[0] != "open notepad" || !strings.HasPrefix(got[1], `yes (in reply to: "[beta] Shall I?")`) {
		t.Errorf("beta took %q", got)
	}
	// The untagged message is ignored without a word: nothing tells a
	// stranger how to address the bot.
	if len(bot.sent) != 0 {
		t.Errorf("sent %q, want nothing", bot.sent)
	}
	// Nothing confirmed yet (hold not over): both still see every update.
	if len(bot.updates) != 4 {
		t.Errorf("server kept %d updates, want 4 while held", len(bot.updates))
	}
}

func TestHeldUpdatesAreConfirmedLater(t *testing.T) {
	bot := &fakeBot{}
	srv := httptest.NewServer(bot)
	defer srv.Close()
	alpha, _ := machineListener(t, srv.URL, "alpha", time.Nanosecond)
	bot.add(7, "@alpha hi", "")
	alpha.PollOnce(context.Background())
	time.Sleep(time.Millisecond)
	alpha.PollOnce(context.Background()) // now past the hold: confirms 7
	alpha.PollOnce(context.Background())
	if len(bot.updates) != 0 {
		t.Errorf("server still holds %d updates", len(bot.updates))
	}
	if got := alpha.readOffset(); got != 7 {
		t.Errorf("offset = %d, want 7", got)
	}
}

func TestNoMachineTakesEverything(t *testing.T) {
	bot := &fakeBot{}
	srv := httptest.NewServer(bot)
	defer srv.Close()
	l, store := machineListener(t, srv.URL, "", 0)
	bot.add(1, "hello", "")
	bot.add(2, "@beta something", "")
	l.PollOnce(context.Background())
	if got := unreadTexts(t, store); len(got) != 2 {
		t.Errorf("without TETHER_MACHINE every message is taken, got %q", got)
	}
}

func TestReplyToPollRoutes(t *testing.T) {
	reply := map[string]any{"message_id": 5, "poll": map[string]any{"question": "[alpha] Which option?"}}
	if _, route := Route("b", repliedText(reply), "alpha"); route != RouteMine {
		t.Errorf("reply to a [alpha] poll routed %s", route)
	}
}
