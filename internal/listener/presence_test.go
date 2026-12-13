package listener

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mrmacsi/any-loop/internal/telegram"
)

func TestPresenceParseMergeRender(t *testing.T) {
	now := time.Date(2026, 12, 12, 13, 47, 30, 0, time.UTC)
	devs := ParsePresence("Devices online: 3\nalpha · 13:45 UTC\nbeta · 13:40 UTC\nold · 23:58 UTC", now)
	if len(devs) != 3 || devs[2].at.Day() != 11 {
		t.Fatalf("parsed %+v (23:58 must be yesterday)", devs)
	}
	got := RenderPresence(MergePresence(devs, "lab", now, false))
	want := "Devices online: 2\nalpha · 13:45 UTC\nlab · 13:47 UTC" // beta and old are stale
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := RenderPresence(MergePresence(devs, "alpha", now, true)); got != "Devices online: 0" {
		t.Errorf("remove: %q", got)
	}
}

// pinBot is a chat with one pinned message, as getChat reports it.
type pinBot struct {
	mu      sync.Mutex
	nextID  int
	texts   map[int]string
	markups map[int]string
	pinned  int
	sends   int
}

func (b *pinBot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	b.mu.Lock()
	defer b.mu.Unlock()
	reply := func(v any) { json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": v}) }
	switch r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:] {
	case "getChat":
		res := map[string]any{"id": 42}
		if b.pinned != 0 {
			res["pinned_message"] = map[string]any{"message_id": b.pinned, "text": b.texts[b.pinned]}
		}
		reply(res)
	case "sendMessage":
		b.nextID++
		b.sends++
		b.texts[b.nextID] = r.Form.Get("text")
		if b.markups == nil {
			b.markups = map[int]string{}
		}
		b.markups[b.nextID] = r.Form.Get("reply_markup")
		reply(map[string]any{"message_id": b.nextID})
	case "editMessageReplyMarkup":
		id, _ := strconv.Atoi(r.Form.Get("message_id"))
		text, ok := b.texts[id]
		if !ok || b.markups[id] == r.Form.Get("reply_markup") {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "description": "Bad Request: message is not modified"})
			return
		}
		b.markups[id] = r.Form.Get("reply_markup")
		reply(map[string]any{"message_id": id, "text": text})
	case "editMessageText":
		id, _ := strconv.Atoi(r.Form.Get("message_id"))
		b.texts[id] = r.Form.Get("text")
		reply(true)
	case "pinChatMessage":
		b.pinned, _ = strconv.Atoi(r.Form.Get("message_id"))
		reply(true)
	}
}

func TestPresenceTwoMachines(t *testing.T) {
	bot := &pinBot{texts: map[int]string{}}
	srv := httptest.NewServer(bot)
	defer srv.Close()
	client := telegram.Client{Token: "T", BaseURL: srv.URL}
	alpha := Presence{Client: client, ChatID: "42", Machine: "alpha"}
	beta := Presence{Client: client, ChatID: "42", Machine: "beta"}
	beta.Client.Tag = "beta" // the shared message must still carry no tag
	ctx := context.Background()

	if err := alpha.Update(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := beta.Update(ctx, false); err != nil {
		t.Fatal(err)
	}
	text := bot.texts[bot.pinned]
	if !strings.HasPrefix(text, "Devices online: 2\nalpha · ") || !strings.Contains(text, "\nbeta · ") {
		t.Fatalf("pinned = %q", text)
	}
	if bot.sends != 1 {
		t.Errorf("sent %d messages, want 1 (the second machine edits it)", bot.sends)
	}
	if err := alpha.Update(ctx, true); err != nil {
		t.Fatal(err)
	}
	if text := bot.texts[bot.pinned]; !strings.HasPrefix(text, "Devices online: 1\nbeta · ") {
		t.Errorf("after alpha stops: %q", text)
	}
}
