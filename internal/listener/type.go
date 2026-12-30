package listener

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

func (l Listener) handleType(ctx context.Context, updateID int, text, replied string) bool {
	text = strings.TrimLeftFunc(text, unicode.IsSpace)
	addressed := l.Machine == ""
	if l.Machine != "" {
		if tag := anyTag.FindStringSubmatchIndex(text); tag != nil && tag[0] == 0 {
			addressed = strings.EqualFold(text[tag[2]:tag[3]], l.Machine)
			text = strings.TrimLeftFunc(text[tag[1]:], unicode.IsSpace)
		} else if tag := replyTag.FindStringSubmatch(strings.TrimSpace(replied)); tag != nil {
			addressed = strings.EqualFold(tag[1], l.Machine)
		} else if l.Env != nil {
			target, _ := l.Env("TETHER_TYPE_MACHINE")
			addressed = strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(target), "@"), l.Machine)
		}
	}
	command := text
	prompt := ""
	if i := strings.IndexFunc(text, unicode.IsSpace); i >= 0 {
		command, prompt = text[:i], strings.TrimLeftFunc(text[i:], unicode.IsSpace)
	}
	if !strings.EqualFold(command, "/type") {
		return false
	}
	if !addressed || l.Role == "coach" {
		return true
	}

	switch {
	case len(l.Owners) == 0:
		l.say(ctx, "/type requires TELEGRAM_OWNER_ID in a group chat.")
	case prompt == "":
		l.say(ctx, "Usage: /type <message>")
	case l.TypePrompt == nil:
		l.say(ctx, "/type is unavailable on this listener.")
	default:
		if err := l.TypePrompt(ctx, prompt); err != nil {
			l.Log(fmt.Sprintf("Claude Code /type (update %d): %v.", updateID, err))
			l.say(ctx, "Claude Code: "+err.Error()+".")
		} else {
			l.Log(fmt.Sprintf("Submitted /type to Claude Code (update %d).", updateID))
			l.say(ctx, "Sent to Claude Code.")
		}
	}
	return true
}
