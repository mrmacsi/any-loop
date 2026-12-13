package listener

import (
	"context"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRelayParseRender(t *testing.T) {
	now := time.Date(2026, 12, 13, 23, 30, 0, 0, time.UTC)
	text := "Devices online: 2\nmac · 23:30 UTC · out win:4521,pi:4530 · got 4519\nwin · 23:29 UTC"
	devs := ParsePresence(text, now)
	if len(devs) != 2 || len(devs[0].out) != 2 || devs[0].out[1] != (RelayRef{To: "pi", ID: 4530}) || len(devs[0].got) != 1 || devs[0].got[0] != 4519 {
		t.Fatalf("parsed %+v", devs)
	}
	if got := RenderPresence(devs); got != text {
		t.Fatalf("render\n%s\nwant\n%s", got, text)
	}
}

// sync is one listener-loop refresh: write this machine's line, then act on
// everyone's lines.
func relaySync(t *testing.T, l Listener) bool {
	t.Helper()
	p := Presence{Client: l.Client, ChatID: l.ChatID, Machine: l.Machine}
	p.Out, p.Got = RelayLine(l.Layout.RuntimeDir())
	devs, err := p.Sync(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	return l.DeliverRelays(context.Background(), devs)
}

func TestRelayMacToWin(t *testing.T) {
	bot := &pinBot{texts: map[int]string{}}
	srv := httptest.NewServer(bot)
	defer srv.Close()
	mac, _ := machineListener(t, srv.URL, "mac", 0)
	win, winStore := machineListener(t, srv.URL, "win", 0)

	// machine:send on mac: the visible message (untagged), then queue it.
	plain := mac.Client
	plain.Tag = ""
	resp, err := plain.Call(context.Background(), "sendMessage", map[string][]string{
		"chat_id": {"42"}, "text": {RelayPrefix("mac", "win") + "check the windows"}, "reply_markup": {RelayButton("⏳ waiting for win")},
	}, 5*time.Second)
	if err != nil || !resp.OK {
		t.Fatal(err)
	}
	id := int(resp.Result().(map[string]any)["message_id"].(float64))
	if err := QueueRelay(mac.Layout.RuntimeDir(), "win", id); err != nil {
		t.Fatal(err)
	}

	relaySync(t, mac)
	if !strings.Contains(bot.texts[bot.pinned], "mac · ") || !strings.Contains(bot.texts[bot.pinned], "out win:"+strconv.Itoa(id)) {
		t.Fatalf("mac line: %q", bot.texts[bot.pinned])
	}
	if !relaySync(t, win) {
		t.Fatal("win should take the message")
	}
	texts := unreadTexts(t, winStore)
	if len(texts) != 1 || !strings.HasPrefix(texts[0], "From mac") || !strings.Contains(texts[0], "check the windows") || !strings.Contains(texts[0], "machine:send mac") {
		t.Fatalf("win inbox = %q", texts)
	}
	if !strings.Contains(bot.markups[id], "delivered to win") {
		t.Fatalf("button = %s", bot.markups[id])
	}

	relaySync(t, win) // writes "got"
	if !strings.Contains(bot.texts[bot.pinned], "got "+strconv.Itoa(id)) {
		t.Fatalf("win receipt: %q", bot.texts[bot.pinned])
	}
	if !relaySync(t, mac) { // sees the receipt, drops it from its outbox
		t.Fatal("mac should settle the receipt")
	}
	relaySync(t, mac)
	relaySync(t, win) // mac no longer lists it: win drops its receipt
	relaySync(t, win)
	relaySync(t, mac)

	final := bot.texts[bot.pinned]
	if strings.Contains(final, "out ") || strings.Contains(final, "got ") {
		t.Fatalf("not settled: %q", final)
	}
	if out, got := RelayLine(mac.Layout.RuntimeDir()); len(out)+len(got) != 0 {
		t.Fatalf("mac state %v %v", out, got)
	}
	if out, got := RelayLine(win.Layout.RuntimeDir()); len(out)+len(got) != 0 {
		t.Fatalf("win state %v %v", out, got)
	}
	if n := len(unreadTexts(t, winStore)); n != 1 {
		t.Fatalf("delivered %d times", n)
	}
}

func TestRelayIgnoresOtherTargetsAndFakes(t *testing.T) {
	bot := &pinBot{texts: map[int]string{}}
	srv := httptest.NewServer(bot)
	defer srv.Close()
	mac, _ := machineListener(t, srv.URL, "mac", 0)
	win, winStore := machineListener(t, srv.URL, "win", 0)

	// A message for pi, and a "relay" whose text does not carry mac's prefix.
	send := func(text string) int {
		r, _ := mac.Client.Call(context.Background(), "sendMessage", map[string][]string{"chat_id": {"42"}, "text": {text}, "reply_markup": {RelayButton("x")}}, 5*time.Second)
		return int(r.Result().(map[string]any)["message_id"].(float64))
	}
	QueueRelay(mac.Layout.RuntimeDir(), "pi", send(RelayPrefix("mac", "pi")+"for pi"))
	QueueRelay(mac.Layout.RuntimeDir(), "win", send("plain text, no prefix"))
	relaySync(t, mac)
	relaySync(t, win)
	if texts := unreadTexts(t, winStore); len(texts) != 0 {
		t.Fatalf("win took %q", texts)
	}
}
