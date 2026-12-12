package app

import (
	"errors"

	"github.com/mrmacsi/any-loop/internal/telegram"
)

// Credentials is the bot and chat for one role.
type Credentials struct {
	Token, ChatID, Role string
}

// Role is this window's role: coder (default), supervisor or coach.
func (a *App) Role() string {
	switch r, _ := a.Env.Get("TETHER_ROLE"); r {
	case "supervisor", "coach":
		return r
	}
	return "coder"
}

// Credentials resolves the bot token and chat id for role ("" = this
// window's role). The coach has its own bot and chat; the supervisor falls
// back to the coder bot.
func (a *App) Credentials(role string) (Credentials, error) {
	if role == "" {
		role = a.Role()
	}
	if role == "coach" {
		token, ok1 := a.Env.Get("TELEGRAM_COACH_BOT_TOKEN")
		chat, ok2 := a.Env.Get("TELEGRAM_COACH_CHAT_ID")
		if !ok1 || !ok2 {
			return Credentials{}, errors.New("TELEGRAM_COACH_BOT_TOKEN and TELEGRAM_COACH_CHAT_ID must be set in .env for the coach role.")
		}
		return Credentials{token, chat, role}, nil
	}
	chat, okChat := a.Env.Get("TELEGRAM_CHAT_ID")
	token, okToken := a.Env.Get("TELEGRAM_BOT_TOKEN")
	if role == "supervisor" {
		if t, ok := a.Env.Get("TELEGRAM_SUPERVISOR_BOT_TOKEN"); ok {
			token, okToken = t, true
		}
	}
	if !okToken || !okChat {
		return Credentials{}, errors.New("TELEGRAM_BOT_TOKEN (or TELEGRAM_SUPERVISOR_BOT_TOKEN for the supervisor) and TELEGRAM_CHAT_ID must be set in .env.")
	}
	return Credentials{token, chat, role}, nil
}

// Telegram is a client for token, honouring TETHER_NO_TELEGRAM and the
// TETHER_TELEGRAM_API base URL override (used by tests with a fake API).
func (a *App) Telegram(token string) telegram.Client {
	base, _ := a.Env.Get("TETHER_TELEGRAM_API")
	return telegram.Client{Token: token, BaseURL: base, Disabled: a.Env.Bool("TETHER_NO_TELEGRAM")}
}
