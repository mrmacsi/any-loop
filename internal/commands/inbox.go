// Package commands holds the Go ports of the tether CLI commands. Each one
// mirrors its PHP counterpart's output, exit codes and channel effects; the
// contract tests in contract/ hold them to that.
package commands

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/jsonx"
)

// All returns every ported command for a.
func All(a *app.App) []cli.Command {
	cmds := []cli.Command{
		InboxRead{a},
		HumanMessage{a},
		StateWrite{a},
		PollOnce{a},
		PollRun{a},
		NotifySend{a},
		SystemListen{a},
		SystemPreflight{a},
		SystemStart{a},
		SystemStop{a},
		SystemDoctor{a},
		InboxMarkRead{a},
		StateReset{a},
		SystemRelay{a},
		SystemPurge{a},
		SystemAutoRespond{a},
		AdminServe{a},
		AdminSetPassword{a},
		AwakeRun{a},
		AwakeStart{a},
		AwakeStop{a},
		AwakeStatus{a},
		SystemUpdate{a},
		SystemAutostart{a},
		SystemStatus{a},
		VoiceSetup{a},
		HookStop{a},
		HookInstall{a},
		MachineSend{a},
		SystemUninstall{a},
	}
	cmds = append(cmds, TaskCommands(a)...)
	return append(cmds, SupCommands(a)...)
}

// printJSON writes v pretty-printed with a trailing newline.
func printJSON(o cli.IO, v any) {
	out, err := jsonx.Pretty(v)
	if err != nil {
		o.Error("encode output: " + err.Error())
		return
	}
	fmt.Fprintf(o.Stdout, "%s\n", out)
}

// InboxRead is inbox:read.
type InboxRead struct{ A *app.App }

func (InboxRead) Name() string { return "inbox:read" }
func (InboxRead) Description() string {
	return "Print unread messages (exit 2 = none). --json for structured output, --all for the full channel, --peek to leave them unread."
}
func (InboxRead) Usage() string { return "php .tether/tether inbox:read [--json|--all] [--peek]" }

func (c InboxRead) Run(in cli.Input, o cli.IO) int {
	store := c.A.Store
	doc, err := store.Read()
	if err != nil {
		o.Error("Channel " + store.Path + " missing or unparseable (user may be mid-edit).")
		return cli.Error
	}
	if in.Has("all") {
		printJSON(o, doc)
		return cli.OK
	}

	unread := channel.Unread(doc)
	// --peek shows unread without consuming it (system:start uses it so the
	// agent's own inbox:read in the next boot step still sees the messages).
	consume := !in.Has("peek")
	ids := make([]string, len(unread))
	for i, m := range unread {
		ids[i] = m.String("id")
	}
	reminders := c.reminders()

	if in.Has("json") {
		payload := jsonx.NewObject().
			Set("has_unread", len(unread) > 0).
			Set("unread_count", len(unread)).
			Set("messages", messagesAny(unread))
		if len(unread) > 0 && consume {
			c.consume(ids)
			payload.Set("auto_marked_read", stringsAny(ids))
		}
		if len(reminders) > 0 {
			payload.Set("reminders", reminders)
		}
		printJSON(o, payload)
		if len(unread) == 0 {
			return cli.Nothing
		}
		return cli.OK
	}

	if len(unread) == 0 {
		o.Line("(no unread)")
		return cli.Nothing
	}
	for _, m := range unread {
		line := m.String("id") + "\t" + m.String("text")
		if img := m.String("image"); img != "" {
			line += "\t[image: " + img + "]"
		}
		o.Line(line)
	}
	o.Line("")
	if consume {
		c.consume(ids)
		o.Line("(auto-marked read: " + strings.Join(ids, ", ") + ")")
	} else {
		o.Line("(peek: left unread)")
	}
	if len(reminders) > 0 {
		parts := make([]string, len(reminders))
		for i, r := range reminders {
			parts[i] = scalar(r)
		}
		o.Line("")
		o.Line("REMINDERS: " + strings.Join(parts, " | "))
	}
	return cli.OK
}

func (c InboxRead) consume(ids []string) {
	c.A.Store.MarkRead(ids)
	c.A.Store.PruneRead(-time.Second)
}

// reminders are the supervisor's notes in runtime/reminders.json, if any.
func (c InboxRead) reminders() []any {
	raw, err := os.ReadFile(filepath.Join(c.A.Layout.RuntimeDir(), "reminders.json"))
	if err != nil {
		return nil
	}
	v, err := jsonx.Decode(raw)
	if err != nil {
		return nil
	}
	switch x := v.(type) {
	case []any:
		return x
	case *jsonx.Object:
		out := make([]any, 0, x.Len())
		for _, k := range x.Keys() {
			val, _ := x.Get(k)
			out = append(out, val)
		}
		return out
	}
	return nil
}

// HumanMessage is human:message.
type HumanMessage struct{ A *app.App }

func (HumanMessage) Name() string { return "human:message" }
func (HumanMessage) Description() string {
	return "Inject a human message into the channel from the terminal (same shape as a Telegram message)."
}
func (HumanMessage) Usage() string {
	return `php .tether/tether human:message "your message" [--image=/abs/path.png]`
}

func (c HumanMessage) Run(in cli.Input, o cli.IO) int {
	text := strings.TrimSpace(strings.Join(in.Positionals(), " "))
	if text == "" {
		o.Error("No message given. " + c.Usage())
		return cli.Error
	}
	image := in.Flag("image", "")
	if image != "" {
		if st, err := os.Stat(image); err != nil || !st.Mode().IsRegular() {
			o.Error("Image not found: " + image)
			return cli.Error
		}
	}
	// "cli-" keeps these ids apart from Telegram update ids while reusing the
	// same dedup-by-id behaviour.
	id := "cli-" + channel.Now().UTC().Format("20060102150405") + "-" + randomHex(3)
	if err := c.A.Store.AppendMessage(id, text, image, "human"); err != nil {
		o.Error("Could not write the message (channel locked or unparseable).")
		return cli.Error
	}
	o.Line("Message queued as " + id + " (author human, unread). The agent will pick it up on its next poll cycle.")
	return cli.OK
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func messagesAny(msgs []channel.Message) []any {
	out := make([]any, len(msgs))
	for i, m := range msgs {
		out[i] = m
	}
	return out
}

func stringsAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// scalar renders a JSON scalar the way PHP's string cast would.
func scalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		if x {
			return "1"
		}
		return ""
	case nil:
		return ""
	case fmt.Stringer:
		return x.String()
	}
	b, _ := jsonx.Compact(v)
	return string(b)
}

func mkdirFor(file string) error { return os.MkdirAll(filepath.Dir(file), 0o775) }

// Short is the one-word name of each everyday command with a plain
// description; the long names keep working, and "tether awake stop" style
// (group + word) works for every command.
func Short() (map[string]string, map[string]string) {
	table := [][3]string{
		{"start", "system:start", "start the listener (and mouse mover)"},
		{"stop", "system:stop", "stop the listener"},
		{"update", "system:update", "update tether and restart what was running"},
		{"status", "system:status", "one-screen status (same as @status)"},
		{"autostart", "system:autostart", "start by itself at login: on | off"},
		{"doctor", "system:doctor", "check the Telegram connection"},
		{"check", "system:preflight", "check the setup before starting"},
		{"voice", "voice:setup", "set up voice notes -> text"},
		{"send", "machine:send", "message the agent on another computer: send <machine> \"text\""},
		{"notify", "notify:send", "send a Telegram message"},
		{"awake", "awake:start", "start the mouse mover (awake stop | awake status)"},
		{"hook", "hook:install", "Stop hook that keeps the agent waiting: on | off | status"},
		{"admin", "admin:serve", "local admin page"},
		{"purge", "system:purge", "delete recent chat messages"},
		{"uninstall", "system:uninstall", "remove tether and everything it installed"},
		{"listen", "system:listen", "run the listener in this terminal"},
		{"relay", "system:relay", "pass a message to the other agent window"},
		{"poll", "poll:run", "wait for the next message (agents)"},
		{"inbox", "inbox:read", "show unread messages"},
		{"mark", "inbox:mark-read", "mark messages read"},
		{"write", "state:write", "update the channel (agents)"},
		{"reset", "state:reset", "reset the channel"},
		{"tasks", "task:list", "show the task queue"},
		{"add", "task:add", "add tasks"},
		{"done", "task:complete", "complete tasks"},
		{"answer", "sup:answer", "answer a question"},
		{"message", "human:message", "type a message as if sent on Telegram"},
	}
	names, help := map[string]string{}, map[string]string{}
	for _, t := range table {
		names[t[0]], help[t[0]] = t[1], t[2]
	}
	return names, help
}

// firstArg is the first positional argument, lowercased ("" when none).
func firstArg(in cli.Input) string {
	if p := in.Positionals(); len(p) > 0 {
		return strings.ToLower(p[0])
	}
	return ""
}
