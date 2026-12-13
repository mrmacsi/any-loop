package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/listener"
	"github.com/mrmacsi/any-loop/internal/poll"
)

// SystemListen is system:listen, the Telegram listener daemon.
type SystemListen struct{ A *app.App }

func (SystemListen) Name() string { return "system:listen" }
func (SystemListen) Description() string {
	return "Telegram getUpdates daemon mirroring messages into the channel (--once, --interval=, --role=)."
}
func (SystemListen) Usage() string {
	return "php .tether/tether system:listen [--once] [--interval=5] [--role=coder|coach]"
}

func (c SystemListen) Run(in cli.Input, o cli.IO) int {
	once := in.Has("once")
	interval := poll.PHPInt(in.Flag("interval", ""))
	if interval == 0 {
		interval = 5
	}
	if interval < 1 {
		interval = 1
	}
	role := in.Flag("role", "")
	if role == "" {
		role = c.A.Role()
	}
	creds, err := c.A.Credentials(role)
	if err != nil {
		o.Error(err.Error())
		return cli.Error
	}

	logger := c.A.Log
	logger.Echo = o.Stdout
	logf := func(m string) { logger.Log(m) }

	path := c.A.Store.Path
	if created, _ := channel.Ensure(path); created {
		logf("Created a clean channel file: " + path)
	}
	logf("Listening for Telegram messages (chat " + creds.ChatID + ", role " + role + "). Channel: " + path)

	l := listener.Listener{
		Client:      c.A.Telegram(creds.Token),
		ChatID:      creds.ChatID,
		Role:        role,
		CoachHandle: coachHandle(c.A),
		Store:       c.A.Store,
		Layout:      c.A.Layout,
		OffsetFile:  c.A.Layout.OffsetFile(c.A.Env.Get),
		Log:         logf,
		Env:         c.A.Env.Get,
		Machine:     c.A.Machine(),
	}
	ownerEnv, _ := c.A.Env.Get("TELEGRAM_OWNER_ID")
	l.Owners = listener.Owners(ownerEnv, creds.ChatID)
	if l.Owners == nil {
		logf("Owner lock OFF: group chat without TELEGRAM_OWNER_ID, so anyone in the group can give orders.")
	} else {
		logf(fmt.Sprintf("Owner lock on: only %d Telegram account(s) can give orders.", len(l.Owners)))
	}
	if l.Machine != "" {
		if v, _ := c.A.Env.Get("TETHER_MACHINE_HOLD"); v != "" {
			if d, err := time.ParseDuration(v); err == nil && d > 0 {
				l.HoldFor = d
			}
		}
		// Short reads: poll more often so messages still arrive quickly.
		if in.Flag("interval", "") == "" {
			interval = 2
		}
		logf("Machine mode: taking messages tagged @" + l.Machine + "; updates confirmed after " + l.Hold().String() + ".")
	}
	var presence *listener.Presence
	if l.Machine != "" && role != "coach" {
		presence = &listener.Presence{Client: l.Client, ChatID: l.ChatID, Machine: l.Machine}
	}
	var presenceAt time.Time
	for {
		stampListener(c.A, role)
		if presence != nil && time.Since(presenceAt) >= listener.PresenceEvery {
			if err := presence.Update(context.Background(), false); err != nil {
				logf("Devices message: " + err.Error())
			}
			presenceAt = time.Now()
		}
		if written := l.PollOnce(context.Background()); written > 0 {
			logf("Wrote " + strconv.Itoa(written) + " message(s) into user_communications.")
		}
		c.A.Store.PruneRead(60 * time.Second)
		if once {
			return cli.OK
		}
		time.Sleep(time.Duration(interval) * time.Second)
	}
}

// coachHandle is TELEGRAM_COACH_HANDLE lowercased with a leading @, or "".
func coachHandle(a *app.App) string {
	h, _ := a.Env.Get("TELEGRAM_COACH_HANDLE")
	h = strings.ToLower(strings.TrimSpace(h))
	if h == "" || strings.HasPrefix(h, "@") {
		return h
	}
	return "@" + h
}

// stampListener writes the heartbeat system:doctor reads, so a listener in
// another container still counts as running.
func stampListener(a *app.App, role string) {
	if role != "coach" {
		role = "coder"
	}
	file := filepath.Join(a.Layout.RuntimeDir(), "listener-"+role+".alive")
	os.MkdirAll(filepath.Dir(file), 0o775)
	os.WriteFile(file, []byte(strconv.FormatInt(time.Now().Unix(), 10)), 0o644)
}
