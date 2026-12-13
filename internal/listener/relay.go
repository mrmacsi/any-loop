package listener

// Machine-to-machine messages. A bot never receives its own messages, so
// one computer cannot simply post a message for another one to read. Instead:
//
//  1. The sender posts the message visibly ("[mac → win] text", with a
//     "waiting for win" button) and lists its id on its own line of the
//     pinned "Devices online" message: "mac · 13:47 UTC · out win:4521".
//  2. The receiver, refreshing that message, sees an id addressed to it and
//     turns the button into "delivered to win". Telegram answers that edit
//     with the whole message, which is how the receiver reads the text. The
//     text goes into its inbox like a message from the human, and its own
//     line says "got 4521".
//  3. The sender sees the receipt and drops the id from its line; the
//     receiver then drops its receipt.
//
// Every machine only ever writes its own line, so a lost edit is simply
// written again on the next refresh.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// RelayKeep is how long an undelivered message (or a receipt) is kept.
	RelayKeep = 24 * time.Hour
	// RelayMax is the most undelivered messages one machine lists at once.
	RelayMax = 20
	// RelayMaxText is the longest relay text accepted (Telegram allows 4096).
	RelayMaxText = 3500
)

type relayOut struct {
	To string `json:"to"`
	ID int    `json:"id"`
	At int64  `json:"at"`
}

type relayGot struct {
	ID   int    `json:"id"`
	From string `json:"from"`
	At   int64  `json:"at"`
}

type relayState struct {
	Out  []relayOut       `json:"out"`
	Got  []relayGot       `json:"got"`
	Seen map[string]int64 `json:"seen"`
}

// RelayFile is where a machine keeps its relay bookkeeping.
func RelayFile(runtimeDir string) string { return filepath.Join(runtimeDir, "relay.json") }

// RelayPrefix starts every machine-to-machine message.
func RelayPrefix(from, to string) string { return "[" + from + " → " + to + "] " }

// RelayButton is the reply markup of a relay message.
func RelayButton(text string) string {
	b, _ := json.Marshal(map[string]any{"inline_keyboard": [][]map[string]string{{{"text": text, "callback_data": "noop"}}}})
	return string(b)
}

// QueueRelay lists a sent message as waiting for delivery to machine to.
func QueueRelay(runtimeDir, to string, id int) error {
	return withRelay(RelayFile(runtimeDir), func(st *relayState) bool {
		st.Out = append(st.Out, relayOut{To: to, ID: id, At: time.Now().Unix()})
		if len(st.Out) > RelayMax {
			st.Out = st.Out[len(st.Out)-RelayMax:]
		}
		return true
	})
}

// RelayLine is what this machine's presence line must carry now.
func RelayLine(runtimeDir string) ([]RelayRef, []int) {
	st := loadRelay(RelayFile(runtimeDir))
	var out []RelayRef
	for _, o := range st.Out {
		out = append(out, RelayRef{To: o.To, ID: o.ID})
	}
	var got []int
	for _, g := range st.Got {
		got = append(got, g.ID)
	}
	return out, got
}

// DeliverRelays reads the presence lines after a refresh: it takes in the
// messages other machines sent this one and settles receipts both ways. It
// reports whether this machine's line must change.
func (l Listener) DeliverRelays(ctx context.Context, devs []device) bool {
	me := l.Machine
	if me == "" {
		return false
	}
	byName := map[string]device{}
	for _, d := range devs {
		byName[d.name] = d
	}
	file := RelayFile(l.Layout.RuntimeDir())
	changed, seenChanged := false, false
	err := withRelay(file, func(st *relayState) bool {
		before := relayKey(st)
		now := time.Now()

		// 1. Messages for this machine.
		for _, d := range devs {
			if d.name == me {
				continue
			}
			for _, r := range d.out {
				if r.To != me {
					continue
				}
				key := strconv.Itoa(r.ID)
				if _, done := st.Seen[key]; !done {
					l.takeRelay(ctx, d.name, r.ID)
					st.Seen[key] = now.Unix()
					seenChanged = true
				}
				if !hasGot(st.Got, r.ID) {
					st.Got = append(st.Got, relayGot{ID: r.ID, From: d.name, At: now.Unix()})
				}
			}
		}

		// 2. Sent messages the receiver confirmed (or that are too old).
		var out []relayOut
		for _, o := range st.Out {
			if d, ok := byName[o.To]; ok && containsInt(d.got, o.ID) {
				l.Log(fmt.Sprintf("Relay: %s got message %d.", o.To, o.ID))
				continue
			}
			if now.Sub(time.Unix(o.At, 0)) > RelayKeep {
				l.Log(fmt.Sprintf("Relay: gave up on message %d for %s (never delivered).", o.ID, o.To))
				continue
			}
			out = append(out, o)
		}
		st.Out = out

		// 3. Receipts the sender no longer needs.
		var got []relayGot
		for _, g := range st.Got {
			d, online := byName[g.From]
			if online && !hasOut(d.out, me, g.ID) {
				continue
			}
			if now.Sub(time.Unix(g.At, 0)) > RelayKeep {
				continue
			}
			got = append(got, g)
		}
		st.Got = got

		for k, at := range st.Seen {
			if now.Sub(time.Unix(at, 0)) > 7*24*time.Hour {
				delete(st.Seen, k)
				seenChanged = true
			}
		}
		changed = relayKey(st) != before
		return changed || seenChanged
	})
	if err != nil {
		l.Log("Relay: " + err.Error())
	}
	return changed
}

// takeRelay marks message id delivered and puts its text in the inbox.
func (l Listener) takeRelay(ctx context.Context, from string, id int) {
	c := l.Client
	c.Tag = ""
	resp, err := c.Call(ctx, "editMessageReplyMarkup", url.Values{
		"chat_id":      {l.ChatID},
		"message_id":   {strconv.Itoa(id)},
		"reply_markup": {RelayButton("✓ delivered to " + l.Machine)},
	}, 15*time.Second)
	if err != nil {
		l.Log(fmt.Sprintf("Relay: could not open message %d from %s: %v", id, from, err))
		return
	}
	msg, _ := resp.Result().(map[string]any)
	text, _ := msg["text"].(string)
	prefix := RelayPrefix(from, l.Machine)
	if !resp.OK || !strings.HasPrefix(text, prefix) {
		l.Log(fmt.Sprintf("Relay: message %d from %s is gone or not a relay (HTTP %d); skipped.", id, from, resp.Status))
		return
	}
	body := strings.TrimSpace(strings.TrimPrefix(text, prefix))
	note := "From " + from + " (the agent on that computer, passing on the human's request): " + body +
		"\n\n(Answer the human as usual. To answer " + from + " itself: tether machine:send " + from + " \"...\")"
	if err := l.Store.AppendMessage("relay-"+strconv.Itoa(id), note, "", "human"); err != nil {
		l.Log(fmt.Sprintf("Relay: could not save message %d: %v", id, err))
		return
	}
	l.Log(fmt.Sprintf("Relay: took message %d from %s.", id, from))
}

func relayKey(st *relayState) string {
	b, _ := json.Marshal([]any{st.Out, st.Got})
	return string(b)
}

func hasGot(list []relayGot, id int) bool {
	for _, g := range list {
		if g.ID == id {
			return true
		}
	}
	return false
}

func hasOut(list []RelayRef, to string, id int) bool {
	for _, r := range list {
		if r.To == to && r.ID == id {
			return true
		}
	}
	return false
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func loadRelay(file string) *relayState {
	st := &relayState{}
	if raw, err := os.ReadFile(file); err == nil {
		json.Unmarshal(raw, st)
	}
	if st.Seen == nil {
		st.Seen = map[string]int64{}
	}
	return st
}

// withRelay runs fn on the relay file under a lock (the listener and
// machine:send both write it); fn returns whether to save.
func withRelay(file string, fn func(*relayState) bool) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o775); err != nil {
		return err
	}
	lock := file + ".lock"
	deadline := time.Now().Add(30 * time.Second)
	for {
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			f.Close()
			break
		}
		if info, serr := os.Stat(lock); serr == nil && time.Since(info.ModTime()) > time.Minute {
			os.Remove(lock) // left by a crashed process
			continue
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("relay file is locked (%s)", lock)
		}
		time.Sleep(100 * time.Millisecond)
	}
	defer os.Remove(lock)
	st := loadRelay(file)
	if !fn(st) {
		return nil
	}
	raw, _ := json.MarshalIndent(st, "", "  ")
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// RelayChangedSince reports whether the relay file changed after t.
func RelayChangedSince(runtimeDir string, t time.Time) bool {
	info, err := os.Stat(RelayFile(runtimeDir))
	return err == nil && info.ModTime().After(t)
}

// OnlineMachines reads the pinned "Devices online" message: the machines
// whose listeners are running.
func (p Presence) OnlineMachines(ctx context.Context) ([]string, error) {
	c := p.Client
	c.Tag = ""
	resp, err := c.Call(ctx, "getChat", url.Values{"chat_id": {p.ChatID}}, 15*time.Second)
	if err != nil {
		return nil, err
	}
	var names []string
	if res, ok := resp.Result().(map[string]any); ok {
		if pinned, ok := res["pinned_message"].(map[string]any); ok {
			if t, _ := pinned["text"].(string); strings.HasPrefix(t, presenceTitle) {
				now := time.Now()
				for _, d := range ParsePresence(t, now) {
					if now.Sub(d.at) <= PresenceStale {
						names = append(names, d.name)
					}
				}
			}
		}
	}
	return names, nil
}
