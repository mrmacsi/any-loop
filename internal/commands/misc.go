package commands

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/poll"
	"github.com/mrmacsi/any-loop/internal/proc"
)

// InboxMarkRead is inbox:mark-read.
type InboxMarkRead struct{ A *app.App }

func (InboxMarkRead) Name() string { return "inbox:mark-read" }
func (InboxMarkRead) Description() string {
	return `Mark message ids read ("all" = every unread; use sparingly).`
}
func (InboxMarkRead) Usage() string { return "php .tether/tether inbox:mark-read <id[,id2]...>|all" }

func (c InboxMarkRead) Run(in cli.Input, o cli.IO) int {
	ids := in.IDList()
	if len(ids) == 0 {
		o.Error(`Provide message ids (comma/space separated) or "all".`)
		return cli.Error
	}
	all := len(ids) == 1 && strings.ToLower(ids[0]) == "all"
	target, scope := ids, strings.Join(ids, ", ")
	if all {
		target, scope = nil, "all unread"
	}
	if err := c.A.Store.MarkRead(target); err != nil {
		o.Line("Failed to mark read.")
		return cli.Error
	}
	// Handled = gone: drop read messages at once (offsets prevent redelivery).
	c.A.Store.PruneRead(-time.Second)
	o.Line("Marked read: " + scope + ".")
	return cli.OK
}

// StateReset is state:reset.
type StateReset struct{ A *app.App }

func (StateReset) Name() string { return "state:reset" }
func (StateReset) Description() string {
	return "Reset the channel to a clean initial state (--keep-tasks/--keep-agents/--keep-user-comms/--dry-run)."
}
func (StateReset) Usage() string {
	return "php .tether/tether state:reset [--keep-agents] [--keep-tasks] [--keep-user-comms] [--dry-run]"
}

func (c StateReset) Run(in cli.Input, o cli.IO) int {
	keep := map[string]bool{
		"agents":              in.Has("keep-agents"),
		"tasks":               in.Has("keep-tasks"),
		"user_communications": in.Has("keep-user-comms"),
	}
	build := func(current *jsonx.Object) *jsonx.Object {
		fresh := channel.Initial("working")
		for key, k := range keep {
			if v, ok := current.Get(key); k && ok && v != nil {
				fresh.Set(key, v)
			}
		}
		return fresh
	}

	if in.Has("dry-run") {
		current, err := c.A.Store.Read()
		if err != nil {
			current = jsonx.NewObject()
		}
		printJSON(o, build(current))
		return cli.OK
	}
	err := c.A.Store.Mutate(func(doc *jsonx.Object) error {
		fresh := build(doc)
		for _, k := range doc.Keys() {
			doc.Delete(k)
		}
		for _, k := range fresh.Keys() {
			v, _ := fresh.Get(k)
			doc.Set(k, v)
		}
		return nil
	})
	if err != nil {
		o.Error("Failed to reset channel (missing/unparseable tether.json or lock failure).")
		return cli.Error
	}
	o.Line("tether.json reset to a clean slate.")
	return cli.OK
}

// SystemRelay is system:relay: hand a note to the other window (coach <-> coder).
type SystemRelay struct{ A *app.App }

func (SystemRelay) Name() string { return "system:relay" }
func (SystemRelay) Description() string {
	return "Relay a message into another window's channel (--to=coach|coder --text=... [--image=] [--notify] [--json])."
}
func (SystemRelay) Usage() string {
	return `php .tether/tether system:relay --to=coach|coder --text="..." [--image=PATH] [--notify] [--json]`
}

func (c SystemRelay) Run(in cli.Input, o cli.IO) int {
	asJSON := in.Has("json")
	fail := func(msg string) int {
		if asJSON {
			out, _ := jsonx.Compact(jsonx.NewObject().Set("ok", false).Set("error", msg))
			o.Line(string(out))
		} else {
			o.Error(msg)
		}
		return cli.Error
	}

	to, text, image := in.Flag("to", ""), in.Flag("text", ""), in.Flag("image", "")
	if to != "coach" && to != "coder" {
		return fail("Usage: " + c.Usage())
	}
	if strings.TrimSpace(text) == "" {
		return fail("A non-empty --text is required.")
	}
	if image != "" && !isRegular(image) {
		return fail("Image not found: " + image)
	}
	author := c.A.Role()
	if author != "coach" && author != "coder" {
		author = "coder"
	}
	if author == to {
		return fail("Refusing to relay to your own role (" + to + "); relay is for the OTHER window.")
	}

	var target string
	if to == "coach" {
		target = orDefault(envValue(c.A, "TETHER_COACH_CHANNEL"), c.A.Layout.Path("coach_channel.json"))
	} else {
		target = orDefault(envValue(c.A, "TETHER_CODER_CHANNEL"), c.A.Layout.Path("tether.json"))
	}
	store := channel.Store{Path: c.A.Layout.Resolve(target)}
	if !isRegular(store.Path) {
		return fail("Target channel does not exist: " + target + " (is the " + to + " window set up?)")
	}
	id := "relay-" + channel.Now().UTC().Format("20060102150405") + "-" + randomDigits(4)
	if err := store.AppendMessage(id, text, image, author); err != nil {
		return fail("Failed to append the relayed message to the target channel.")
	}
	if in.Has("notify") {
		// Transparency ping from this window's own bot; best effort.
		runSelf("notify:send", "--role="+author, "--message="+text)
	}
	if asJSON {
		out, _ := jsonx.Compact(jsonx.NewObject().Set("ok", true).Set("id", id).Set("to", to).Set("author", author).Set("channel", target))
		o.Line(string(out))
	} else {
		o.Line("Relayed to " + to + " (as " + author + "): " + text)
	}
	return cli.OK
}

func envValue(a *app.App, key string) string {
	v, _ := a.Env.Get(key)
	return v
}

// randomDigits is n random decimal digits (first never 0), like random_int(1000, 9999).
func randomDigits(n int) string {
	b := []byte(randomHex(n)[:n])
	for i := range b {
		b[i] = '0' + b[i]%10
	}
	if b[0] == '0' {
		b[0] = '1'
	}
	return string(b)
}

// runSelf runs this binary with args and waits; output is discarded.
func runSelf(args ...string) {
	if exe := selfExe(); exe != "" {
		proc.Command(exe, args...).Run()
	}
}

// SystemPurge is system:purge: delete recent chat messages (Telegram only
// allows bots to delete messages under 48 hours old).
type SystemPurge struct{ A *app.App }

func (SystemPurge) Name() string { return "system:purge" }
func (SystemPurge) Description() string {
	return "Delete recent (<48h) Telegram chat messages by walking message ids backwards."
}
func (SystemPurge) Usage() string {
	return "php .tether/tether system:purge [--lookback=800] [--max-misses=60] [--quiet]"
}

func (c SystemPurge) Run(in cli.Input, o cli.IO) int {
	lookback := atLeastOne(poll.PHPInt(in.Flag("lookback", "")), 800)
	maxMisses := atLeastOne(poll.PHPInt(in.Flag("max-misses", "")), 60)
	quiet := in.Has("quiet")
	creds, err := c.A.Credentials("")
	if err != nil {
		o.Error(err.Error())
		return cli.Error
	}
	say := func(m string) {
		if !quiet {
			o.Line(m)
		}
	}
	client := c.A.Telegram(creds.Token)
	ctx := context.Background()

	probe, err := client.Call(ctx, "sendMessage", url.Values{
		"chat_id": {creds.ChatID}, "text": {"purging..."}, "disable_notification": {"true"},
	}, 15*time.Second)
	res, _ := probe.Result().(map[string]any)
	maxF, isNum := res["message_id"].(float64)
	if err != nil || !isNum || maxF != float64(int(maxF)) {
		o.Error("Could not determine latest message_id (probe failed).")
		return cli.Error
	}
	maxID := int(maxF)
	floor := maxID - lookback + 1
	if floor < 1 {
		floor = 1
	}
	say(fmt.Sprintf("Probe message_id=%d; scanning down to %d.", maxID, floor))

	deleted, misses := 0, 0
	for id := maxID; id >= floor; id-- {
		resp, err := client.Call(ctx, "deleteMessage", url.Values{
			"chat_id": {creds.ChatID}, "message_id": {strconv.Itoa(id)},
		}, 15*time.Second)
		if err == nil && resp.Status == 429 {
			retry := 1
			if p, ok := resp.Body["parameters"].(map[string]any); ok {
				if n, ok := p["retry_after"].(float64); ok {
					retry = int(n)
				}
			}
			time.Sleep(time.Duration(max(1, retry)) * time.Second)
			id++ // retry this id
			continue
		}
		if err == nil && resp.OK && resp.Result() == true {
			deleted++
			misses = 0
			continue
		}
		misses++ // too old, already gone or not found
		if misses >= maxMisses {
			say(fmt.Sprintf("Stopping: %d consecutive non-deletable ids (past the 48h window).", maxMisses))
			break
		}
	}
	say(fmt.Sprintf("Deleted %d message(s).", deleted))
	return cli.OK
}
