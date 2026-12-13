package commands

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/daemons"
	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/poll"
	"github.com/mrmacsi/any-loop/internal/proc"
	"github.com/mrmacsi/any-loop/internal/waiter"
)

// PollOnce is poll:once.
type PollOnce struct{ A *app.App }

func (PollOnce) Name() string { return "poll:once" }
func (PollOnce) Description() string {
	return "Single poll cycle + heartbeat; emits next_wait_ms for callers driving their own cadence."
}
func (PollOnce) Usage() string {
	return "php .tether/tether poll:once [--cycle=N] [--max-cycles=100] [--no-heartbeat] [--pretty]"
}

func (c PollOnce) Run(in cli.Input, o cli.IO) int {
	cycle := atLeastOne(poll.PHPInt(in.Flag("cycle", "")), 1)
	maxCycles := atLeastOne(poll.PHPInt(in.Flag("max-cycles", "")), poll.MaxCycles)
	r := pollService(c.A).Once(cycle, maxCycles, !in.Has("no-heartbeat"))
	return emitPoll(o, r, in.Has("pretty"))
}

// PollRun is poll:run.
type PollRun struct{ A *app.App }

func (PollRun) Name() string { return "poll:run" }
func (PollRun) Description() string {
	return "Blocking tiered poll loop; returns when actionable (exit 0) / idle cap (3) / close_now (4)."
}
func (PollRun) Usage() string {
	return "php .tether/tether poll:run [--pretty] [--max-cycles=100] [--no-heartbeat]"
}

func (c PollRun) Run(in cli.Input, o cli.IO) int {
	maxCycles := atLeastOne(poll.PHPInt(in.Flag("max-cycles", "")), poll.MaxCycles)
	// The wait marker lets the Stop hook and the listener see that someone
	// is waiting for messages (see package waiter).
	done := waiter.Start(waiter.File(c.A.Layout.RuntimeDir(), c.A.Store.Path))
	r := pollService(c.A).Run(maxCycles, !in.Has("no-heartbeat"))
	done(r.Code)
	return emitPoll(o, r, in.Has("pretty"))
}

// atLeastOne is PHP's max(1, (int) $v ?: $def).
func atLeastOne(v, def int) int {
	if v == 0 {
		v = def
	}
	if v < 1 {
		return 1
	}
	return v
}

func emitPoll(o cli.IO, r poll.Result, pretty bool) int {
	var out []byte
	if pretty {
		out, _ = jsonx.Pretty(r.Payload)
	} else {
		out, _ = jsonx.Compact(r.Payload)
	}
	fmt.Fprintf(o.Stdout, "%s\n", out)
	return r.Code
}

func pollService(a *app.App) poll.Service {
	return poll.Service{
		Store:          a.Store,
		RemindEvery:    selfRemindEvery(a),
		Anchor:         func() string { return selfRemindAnchor(a) },
		StopBackground: func() bool { return stopBackground(a) },
	}
}

// selfRemindEvery is TETHER_CODER_SELF_REMIND_SECONDS (default 60 min, min 60 s).
func selfRemindEvery(a *app.App) time.Duration {
	return time.Duration(a.Env.Int("TETHER_CODER_SELF_REMIND_SECONDS", 3600, 60)) * time.Second
}

// selfRemindAnchor carries the hard constraints itself, so acting on it does
// not need a full re-read of the docs.
func selfRemindAnchor(a *app.App) string {
	minutes := int(math.Round(selfRemindEvery(a).Minutes()))
	if minutes < 1 {
		minutes = 1
	}
	return fmt.Sprintf("CODER SELF-ANCHOR (every ~%dm). Confirm these still hold, then resume polling silently:\n", minutes) +
		"1. Subagent tool (Task/Agent/spawn) FORBIDDEN; do all work yourself.\n" +
		"2. No deploy/destructive/prod action without CONFIRM (dry_run gate).\n" +
		"3. Channel writes only via `tether state:write` over stdin.\n" +
		"4. No AskQuestion popups and no questions in the agent chat: questions_for_user only.\n" +
		"5. Substantive tasks: post your plan as a question and let the supervisor confirm.\n" +
		"6. NEVER exit the poll loop; only the human's 'stop' or close_now ends it.\n" +
		"7. Supervisor 're-read' reminders: re-read the full docs, always.\n" +
		"8. TELEGRAM ONLY: write nothing in the desktop chat.\n" +
		"9. One task at a time via tether task:*, commit after each.\n" +
		"Re-read " + a.Layout.Path("docs/boot.coder.md") + " + coder-polling.md ONLY if any line above is unfamiliar\n" +
		"or your context was just summarized.\n"
}

// stopBackground kills the daemons on @close. TETHER_STOP_SCRIPT swaps in a
// bash script (tests).
func stopBackground(a *app.App) bool {
	if script, ok := a.Env.Get("TETHER_STOP_SCRIPT"); ok {
		path := a.Layout.Resolve(script)
		if _, err := os.Stat(path); err != nil {
			a.Log.Log("@close teardown skipped: stop script missing (" + path + ")")
			return false
		}
		out, err := proc.Command("bash", path).CombinedOutput()
		a.Log.Log("@close teardown " + teardownStatus(err) + ": " + firstLines(string(out), 12))
		return err == nil
	}
	stopped, left := stopDaemons(a, false, nil)
	msg := "@close teardown ok: stopped none"
	if len(left) > 0 {
		msg = "@close teardown incomplete: stopped none"
	}
	if len(stopped) > 0 {
		msg = strings.Replace(msg, "stopped none", "stopped "+daemons.Describe(stopped), 1)
	}
	if len(left) > 0 {
		msg += "; still running " + daemons.Describe(left)
	}
	a.Log.Log(msg)
	return len(left) == 0
}

func teardownStatus(err error) string {
	if err == nil {
		return "ok"
	}
	if exit, ok := err.(*exec.ExitError); ok {
		return fmt.Sprintf("exit %d", exit.ExitCode())
	}
	return "failed"
}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.Join(lines, " | ")
}
