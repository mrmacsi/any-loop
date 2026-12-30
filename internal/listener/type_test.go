package listener

import (
	"context"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestTypePrompt(t *testing.T) {
	const prompt = "Check @someone, @coach and @mac.\nKeep  these spaces and café."
	for _, tt := range []struct {
		name, text, replied, machine, role, defaultMachine string
		chat, user                                         int
		fail                                               bool
		wantPrompt, wantReply, wantInbox                   string
	}{
		{name: "private owner", text: "/type " + prompt, wantPrompt: prompt, wantReply: "Sent to Claude Code."},
		{name: "group owner", chat: -42, text: "/type\n" + prompt, wantPrompt: prompt, wantReply: "Sent to Claude Code."},
		{name: "group without owner", chat: -42, user: 7, text: "/type " + prompt, wantReply: "/type requires TELEGRAM_OWNER_ID"},
		{name: "blocked private sender", user: 7, text: "/type " + prompt, wantReply: "Blocked a message"},
		{name: "machine tag", machine: "mac", text: "@Mac: /type " + prompt, wantPrompt: prompt, wantReply: "Sent to Claude Code."},
		{name: "machine reply", machine: "mac", replied: "[mac] Ready.", text: "/type " + prompt, wantPrompt: prompt, wantReply: "Sent to Claude Code."},
		{name: "other machine", machine: "mac", text: "@pc /type " + prompt},
		{name: "untagged", machine: "mac", text: "/type " + prompt},
		{name: "default machine", machine: "mac", defaultMachine: "mac", text: "/type " + prompt, wantPrompt: prompt, wantReply: "Sent to Claude Code."},
		{name: "default elsewhere", machine: "pc", defaultMachine: "mac", text: "/type " + prompt},
		{name: "explicit tag overrides default", machine: "mac", defaultMachine: "mac", text: "@pc /type " + prompt},
		{name: "reply overrides default", machine: "mac", defaultMachine: "mac", replied: "[pc] Ready.", text: "/type " + prompt},
		{name: "coach", role: "coach", text: "/type " + prompt},
		{name: "empty", text: "/type  \n  ", wantReply: "Usage: /type <message>"},
		{name: "driver error", text: "/type " + prompt, fail: true, wantPrompt: prompt, wantReply: "Claude Code: existing draft."},
		{name: "ordinary message", text: "/types " + prompt, wantInbox: "/types " + prompt},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chatID, chatType, senderID, owner := "42", "private", tt.user, ""
			if senderID == 0 {
				senderID = 42
			}
			if tt.chat < 0 {
				chatID, chatType = "-42", "group"
				if tt.user == 0 {
					owner = "42"
				}
			}
			bot := &fakeBot{}
			bot.add(1, tt.text, tt.replied)
			msg := bot.updates[0]["message"].(map[string]any)
			msg["chat"] = map[string]any{"id": chatID, "type": chatType}
			msg["from"] = map[string]any{"id": senderID}
			srv := httptest.NewServer(bot)
			defer srv.Close()
			l, store := machineListener(t, srv.URL, tt.machine, 0)
			l.ChatID, l.Owners = chatID, Owners(owner, chatID)
			l.CoachHandle = "@coach"
			l.Env = func(key string) (string, bool) { return tt.defaultMachine, key == "TETHER_TYPE_MACHINE" }
			if tt.role != "" {
				l.Role = tt.role
			}
			var typed []string
			l.TypePrompt = func(_ context.Context, text string) error {
				typed = append(typed, text)
				if tt.fail {
					return errors.New("existing draft")
				}
				return nil
			}
			l.PollOnce(context.Background())
			l.PollOnce(context.Background())
			if !slices.Equal(typed, optionalText(tt.wantPrompt)) {
				t.Errorf("typed %q, want %q", typed, tt.wantPrompt)
			}
			if got := unreadTexts(t, store); !slices.Equal(got, optionalText(tt.wantInbox)) {
				t.Errorf("inbox %q, want %q", got, tt.wantInbox)
			}
			if tt.wantReply == "" {
				if len(bot.sent) != 0 {
					t.Errorf("unexpected Telegram replies %q", bot.sent)
				}
			} else if len(bot.sent) != 1 || !strings.Contains(bot.sent[0], tt.wantReply) {
				t.Errorf("Telegram replies %q, want one containing %q", bot.sent, tt.wantReply)
			}
		})
	}
}

func optionalText(text string) []string {
	if text == "" {
		return nil
	}
	return []string{text}
}
