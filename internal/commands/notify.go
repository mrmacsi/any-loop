package commands

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/notifier"
)

// NotifySend is notify:send.
type NotifySend struct{ A *app.App }

func (NotifySend) Name() string { return "notify:send" }
func (NotifySend) Description() string {
	return "Send a Telegram summary/message (--message=, --photo=, --document=, --role=)."
}
func (NotifySend) Usage() string {
	return `php .tether/tether notify:send "message text" [--photo=PATH|--document=PATH] [--role=coder|supervisor]`
}

func (c NotifySend) Run(in cli.Input, o cli.IO) int {
	role := in.Flag("role", "")
	creds, err := c.A.Credentials(role)
	if err != nil {
		o.Error(err.Error())
		return cli.Error
	}
	ctx := context.Background()
	sender := notifier.Sender{Client: c.A.Telegram(creds.Token), ChatID: creds.ChatID, Buttons: creds.Role != "coach" && buttonsEnabled(c.A)}
	pollState := filepath.Join(c.A.Layout.RuntimeDir(), "poll_state.json")

	message := strings.Join(in.Positionals(), " ")
	if message == "" {
		message = in.Flag("message", "")
	}

	// Questions with options go out as polls first; the text then leaves
	// them out. Documents are pure deliverables and skip this.
	if !in.Has("document") {
		if doc, err := c.A.Store.Read(); err == nil {
			os.MkdirAll(filepath.Dir(pollState), 0o775)
			sender.SendQuestionPolls(ctx, doc, pollState)
		}
	}

	if in.Has("document") {
		return c.sendFile(ctx, o, sender, role, "sendDocument", "document", in.Flag("document", ""), message, "Document not found: ", "Telegram document sent.", 120*time.Second)
	}
	if in.Has("photo") {
		return c.sendFile(ctx, o, sender, role, "sendPhoto", "photo", in.Flag("photo", ""), message, "Image not found: ", "Telegram photo sent.", 60*time.Second)
	}

	text := ""
	if doc, err := c.A.Store.Read(); err == nil {
		state := notifier.LoadPollState(pollState)
		if message != "" {
			text = notifier.AppendSummary(message, doc, state)
		} else {
			text = notifier.Summarize(doc, state)
		}
	} else if message != "" {
		text = message
	}
	if strings.TrimSpace(text) == "" {
		o.Line("Nothing to send.")
		return cli.OK
	}

	ok, failure, err := sender.SendTextChunks(ctx, text)
	if err != nil {
		o.Error("Request failed: " + err.Error())
		return cli.Error
	}
	if !ok {
		o.Error("Telegram sendMessage failed." + notifier.DescribeFailure(failure, role))
		return cli.Error
	}
	o.Line("Telegram notification sent.")
	return cli.OK
}

// sendFile uploads a photo or document with the literal message as its
// caption (no summary appended); caption overflow follows as text.
func (c NotifySend) sendFile(ctx context.Context, o cli.IO, sender notifier.Sender, role, method, field, path, message, missing, done string, timeout time.Duration) int {
	caption, rest := notifier.SplitAt(message, notifier.CaptionMax)
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
		o.Error("Send failed: " + missing + path)
		return cli.Error
	}
	fields := map[string]string{"chat_id": sender.ChatID}
	if caption != "" {
		fields["caption"] = caption
	}
	resp, err := sender.Client.Upload(ctx, method, fields, field, path, timeout)
	if err != nil {
		o.Error("Send failed: " + err.Error())
		return cli.Error
	}
	if !resp.OK {
		o.Error("Telegram returned HTTP " + strconv.Itoa(resp.Status))
		return cli.Error
	}
	if strings.TrimSpace(rest) != "" {
		ok, failure, err := sender.SendTextChunks(ctx, rest)
		if err != nil {
			o.Error("Send failed: " + err.Error())
			return cli.Error
		}
		if !ok {
			kind := strings.TrimPrefix(strings.TrimSuffix(done, " sent."), "Telegram ")
			o.Error("Telegram " + kind + " sent, but follow-up text failed." + notifier.DescribeFailure(failure, role))
			return cli.Error
		}
	}
	o.Line(done)
	return cli.OK
}

// buttonsEnabled: questions get tap-to-answer buttons unless TETHER_BUTTONS=0
// (then native polls, as before).
func buttonsEnabled(a *app.App) bool {
	v, ok := a.Env.Get("TETHER_BUTTONS")
	return !ok || strings.TrimSpace(v) != "0"
}
