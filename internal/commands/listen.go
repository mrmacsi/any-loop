package commands

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/claudedesktop"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/listener"
	"github.com/mrmacsi/any-loop/internal/notifier"
	"github.com/mrmacsi/any-loop/internal/poll"
	"github.com/mrmacsi/any-loop/internal/proc"
	"github.com/mrmacsi/any-loop/internal/status"
	"github.com/mrmacsi/any-loop/internal/waiter"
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

	if !once && !c.A.Env.Bool(listener.ChildEnv) && watchdogEnabled(c.A) {
		if exe, err := os.Executable(); err == nil {
			return c.watch(exe, role, creds, logf)
		}
		logf("Watchdog off: cannot find this program's path.")
	}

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
		TypePrompt:  claudedesktop.Submit,
	}
	startedAt := time.Now()
	l.StatusCard = func() string {
		return statusCard(c.A, "up "+status.Duration(time.Since(startedAt)))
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
	// Unanswered-message note: on the host only (a container cannot see
	// the agent's poll:run), never in --once runs.
	waitFile := waiter.File(c.A.Layout.RuntimeDir(), c.A.Store.Path)
	checkWaiting := !once && role != "coach" && !listener.InContainer()
	var waitingAt time.Time
	for {
		stampListener(c.A, role)
		// The devices message also carries machine-to-machine messages
		// (listener/relay.go): refresh it every minute, and at once when
		// machine:send queued one or a delivery changed this line.
		rt := c.A.Layout.RuntimeDir()
		if presence != nil && (time.Since(presenceAt) >= listener.PresenceEvery || listener.RelayChangedSince(rt, presenceAt)) {
			presence.Out, presence.Got = listener.RelayLine(rt)
			devs, err := presence.Sync(context.Background(), false)
			changed := err == nil && l.DeliverRelays(context.Background(), devs)
			presenceAt = time.Now()
			if err != nil {
				logf("Devices message: " + err.Error())
			}
			if changed {
				presenceAt = time.Time{} // write the new receipts right away
			}
		}
		if written := l.PollOnce(context.Background()); written > 0 {
			logf("Wrote " + strconv.Itoa(written) + " message(s) into user_communications.")
		}
		if checkWaiting && time.Since(waitingAt) >= 30*time.Second {
			// No marker yet: this agent never used poll:run, so there is
			// nothing to judge by.
			if m, ok := waiter.Read(waitFile); ok {
				l.CheckUnanswered(context.Background(), m.Waiting(waiter.Alive), time.Now())
			}
			waitingAt = time.Now()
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

// watchdogEnabled is false only with TETHER_WATCHDOG=0.
func watchdogEnabled(a *app.App) bool {
	v, ok := a.Env.Get("TETHER_WATCHDOG")
	return !ok || strings.TrimSpace(v) != "0"
}

// watch runs the listener as a child process and restarts it whenever it
// exits on its own, telling the owner on Telegram.
func (c SystemListen) watch(exe, role string, creds app.Credentials, logf func(string)) int {
	args := os.Args[1:]
	done := make(chan struct{})
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	go func() { <-sigs; close(done) }()

	sender := notifier.Sender{Client: c.A.Telegram(creds.Token), ChatID: creds.ChatID}
	w := listener.Watchdog{
		Spawn: func() *exec.Cmd {
			cmd := proc.Command(exe, args...)
			cmd.Env = append(os.Environ(), listener.ChildEnv+"=1", "TETHER_NO_LAUNCHER=1")
			cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, os.Stdout, os.Stderr
			return cmd
		},
		StopFile: listener.StopFileFor(c.A.Layout.RuntimeDir(), role),
		Notify: func(m string) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if ok, _, err := sender.SendTextChunks(ctx, m); err != nil || !ok {
				logf("Watchdog: could not send the alert.")
			}
		},
		Log:  logf,
		Done: done,
		Sleep: func(d time.Duration) bool {
			select {
			case <-done:
				return false
			case <-time.After(d):
				return true
			}
		},
		Now:     time.Now,
		Backoff: listener.DefaultBackoff,
	}
	w.Run()
	return cli.OK
}
