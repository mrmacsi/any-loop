package commands

import (
	"context"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/listener"
)

var machineName = regexp.MustCompile(`^[a-z0-9_-]+$`)

// MachineSend is machine:send: a message for the agent on another computer
// that shares this bot (see listener/relay.go). It shows in the chat as
// "[mac → win] text" and lands in the other machine's inbox.
type MachineSend struct{ A *app.App }

func (MachineSend) Name() string { return "machine:send" }
func (MachineSend) Description() string {
	return "Send a message to the agent on another computer that shares this bot (it lands in that agent's inbox)."
}
func (MachineSend) Usage() string {
	return `tether machine:send <machine> "text"   (or --to=<machine> --text=..., or the text on stdin)`
}

func (c MachineSend) Run(in cli.Input, o cli.IO) int {
	me := c.A.Machine()
	if me == "" {
		o.Line("machine:send needs machine mode on this computer: other computers would not know who sent the message.")
		return cli.Error
	}
	args := in.Positionals()
	to := in.Flag("to", "")
	if to == "" && len(args) > 0 {
		to, args = args[0], args[1:]
	}
	to = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(to), "@"))
	text := in.Flag("text", "")
	if text == "" {
		text = strings.Join(args, " ")
	}
	if text == "" && o.Stdin != nil {
		raw, _ := io.ReadAll(io.LimitReader(o.Stdin, 1<<20))
		text = string(raw)
	}
	text = strings.TrimSpace(text)
	switch {
	case !machineName.MatchString(to):
		o.Line("Usage: " + c.Usage())
		return cli.Error
	case to == me:
		o.Line("That is this computer (" + me + ").")
		return cli.Error
	case text == "":
		o.Line("Nothing to send. Usage: " + c.Usage())
		return cli.Error
	case len([]rune(text)) > listener.RelayMaxText:
		o.Line("Too long: keep it under " + strconv.Itoa(listener.RelayMaxText) + " characters (put details in a file and send its path).")
		return cli.Error
	}

	creds, err := c.A.Credentials("coder")
	if err != nil {
		o.Line(err.Error())
		return cli.Error
	}
	client := c.A.Telegram(creds.Token)
	client.Tag = "" // the relay prefix names both machines
	ctx := context.Background()
	resp, err := client.Call(ctx, "sendMessage", url.Values{
		"chat_id":      {creds.ChatID},
		"text":         {listener.RelayPrefix(me, to) + text},
		"reply_markup": {listener.RelayButton("⏳ waiting for " + to)},
	}, 20*time.Second)
	if err != nil {
		o.Line("Could not send: " + err.Error())
		return cli.Error
	}
	sent, _ := resp.Result().(map[string]any)
	id, _ := sent["message_id"].(float64)
	if !resp.OK || id == 0 {
		o.Line("Could not send (HTTP " + strconv.Itoa(resp.Status) + ").")
		return cli.Error
	}
	if err := listener.QueueRelay(c.A.Layout.RuntimeDir(), to, int(id)); err != nil {
		o.Line("Sent, but could not queue it for delivery: " + err.Error())
		return cli.Error
	}
	o.Line("Sent to " + to + " (message " + strconv.Itoa(int(id)) + "). This computer's listener hands it over; it turns to \"delivered\" in the chat when " + to + " has it.")
	p := listener.Presence{Client: client, ChatID: creds.ChatID, Machine: me}
	if names, err := p.OnlineMachines(ctx); err == nil && !contains(names, to) {
		o.Line(to + " is not online right now: it gets the message when its listener runs (kept for 24 hours).")
	}
	return cli.OK
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
