package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/awake"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/daemons"
)

// awakeEnabled: the mouse mover starts with tether unless TETHER_AWAKE is
// 0/false/off/no in .env.
func awakeEnabled(a *app.App) bool {
	v, _ := a.Env.Get("TETHER_AWAKE")
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

// awakeArgs are the awake:run arguments from .env (TETHER_AWAKE_INTERVAL,
// TETHER_AWAKE_CLICK), or the given ones when there are any.
func awakeArgs(a *app.App, given []string) []string {
	if len(given) > 0 {
		return given
	}
	var args []string
	if v, _ := a.Env.Get("TETHER_AWAKE_INTERVAL"); strings.TrimSpace(v) != "" {
		args = append(args, "interval="+strings.TrimSpace(v))
	}
	if v, _ := a.Env.Get("TETHER_AWAKE_CLICK"); isYes(v) {
		args = append(args, "click")
	}
	return args
}

func isYes(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "on", "yes", "y":
		return true
	}
	return false
}

func awakeLog(a *app.App) string { return filepath.Join(a.Layout.LogsDir(), "awake.log") }

// startAwake spawns awake:run in the background unless one already runs.
func startAwake(a *app.App, d daemons.Daemons, args []string, o cli.IO) bool {
	if len(d.Awakes()) > 0 {
		o.Line("Awake: already running (mouse mover).")
		return true
	}
	cfg, err := awake.ParseArgs(args)
	if err != nil {
		o.Line("Awake: not started: " + err.Error())
		return false
	}
	spawn := append([]string{"awake:run"}, args...)
	if err := daemons.SpawnOnHost(selfExe(), spawn, filepath.Join(a.Layout.LogsDir(), "awake.out.log"), nil); err != nil {
		o.Line("Awake: FAILED to start: " + err.Error())
		return false
	}
	what := "moves the mouse"
	if cfg.Click {
		what = "moves the mouse and clicks on empty desktop"
	}
	o.Line("Awake: started, " + what + " every " + cfg.Interval.String() + " (log: " + a.Layout.Path("logs/awake.log") + "). Stop it: " + a.Layout.CLI() + " awake:stop")
	return true
}

// AwakeRun is awake:run.
type AwakeRun struct{ A *app.App }

func (AwakeRun) Name() string { return "awake:run" }
func (AwakeRun) Description() string {
	return "Mouse mover in the foreground: keeps the computer awake, [click] only on empty desktop, [interval=1m]. Logs to logs/awake.log."
}
func (AwakeRun) Usage() string { return "php .tether/tether awake:run [click] [interval=1m]" }

func (c AwakeRun) Run(in cli.Input, o cli.IO) int {
	cfg, err := awake.ParseArgs(in.Positionals())
	if err != nil {
		o.Error(err.Error())
		o.Error(awake.Usage)
		return cli.Error
	}
	if err := os.MkdirAll(c.A.Layout.LogsDir(), 0o775); err != nil {
		o.Error(err.Error())
		return cli.Error
	}
	f, err := os.OpenFile(awakeLog(c.A), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		o.Error("cannot open " + awakeLog(c.A) + ": " + err.Error())
		return cli.Error
	}
	defer f.Close()
	var w io.Writer = f
	if out, ok := o.Stdout.(*os.File); ok && term.IsTerminal(int(out.Fd())) {
		w = io.MultiWriter(o.Stdout, f)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if _, err := awake.Run(ctx, cfg, w); err != nil {
		io.WriteString(f, "error: "+err.Error()+"\n")
		o.Error("awake: " + err.Error())
		return cli.Error
	}
	return cli.OK
}

// AwakeStart is awake:start.
type AwakeStart struct{ A *app.App }

func (AwakeStart) Name() string { return "awake:start" }
func (AwakeStart) Description() string {
	return "Start the mouse mover in the background (args or TETHER_AWAKE_INTERVAL/TETHER_AWAKE_CLICK from .env)."
}
func (AwakeStart) Usage() string { return "php .tether/tether awake:start [click] [interval=1m]" }

func (c AwakeStart) Run(in cli.Input, o cli.IO) int {
	return exitFor(startAwake(c.A, daemonsFor(c.A), awakeArgs(c.A, in.Positionals()), o))
}

// AwakeStop is awake:stop.
type AwakeStop struct{ A *app.App }

func (AwakeStop) Name() string        { return "awake:stop" }
func (AwakeStop) Description() string { return "Stop the background mouse mover." }
func (AwakeStop) Usage() string       { return "php .tether/tether awake:stop" }

func (c AwakeStop) Run(in cli.Input, o cli.IO) int {
	d := daemonsFor(c.A)
	if len(d.Awakes()) == 0 {
		o.Line("Awake: was not running.")
		return cli.OK
	}
	if stopped := d.StopAwake(); len(stopped) > 0 {
		o.Line("Awake: stopped (" + daemons.Describe(stopped) + ").")
		return cli.OK
	}
	o.Line("Awake: could not stop it.")
	return cli.Error
}

// AwakeStatus is awake:status.
type AwakeStatus struct{ A *app.App }

func (AwakeStatus) Name() string { return "awake:status" }
func (AwakeStatus) Description() string {
	return "Is the mouse mover running? Exit 0 = running, 2 = not running."
}
func (AwakeStatus) Usage() string { return "php .tether/tether awake:status" }

func (c AwakeStatus) Run(in cli.Input, o cli.IO) int {
	procs := daemonsFor(c.A).Awakes()
	if len(procs) == 0 {
		o.Line("Awake: not running.")
		return cli.Nothing
	}
	var pids []int
	for pid := range procs {
		pids = append(pids, pid)
	}
	o.Line("Awake: running (" + daemons.Describe(pids) + "). Log: " + c.A.Layout.Path("logs/awake.log"))
	return cli.OK
}

// stopAwakeOnStop handles the mouse mover during system:stop: --awake=stop
// or --awake=keep decide; otherwise a terminal is asked [Y/n], and a
// non-interactive caller (an agent) leaves it running.
func stopAwakeOnStop(a *app.App, d daemons.Daemons, in cli.Input, o cli.IO) {
	if len(d.Awakes()) == 0 {
		return
	}
	choice := strings.ToLower(in.Flag("awake", ""))
	if choice == "" {
		if f, ok := o.Stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
			fmt.Fprint(o.Stdout, "Stop the mouse mover (awake) too? [Y/n] ")
			var answer string
			buf := make([]byte, 64)
			if n, _ := f.Read(buf); n > 0 {
				answer = strings.ToLower(strings.TrimSpace(string(buf[:n])))
			}
			if answer == "" || answer == "y" || answer == "yes" {
				choice = "stop"
			} else {
				choice = "keep"
			}
		}
	}
	switch choice {
	case "stop":
		if stopped := d.StopAwake(); len(stopped) > 0 {
			o.Line("Awake: stopped (" + daemons.Describe(stopped) + ").")
		} else {
			o.Line("Awake: could not stop it; try " + a.Layout.CLI() + " awake:stop")
		}
	case "keep":
		o.Line("Awake: left running. Stop it later: " + a.Layout.CLI() + " awake:stop")
	default:
		o.Line("Awake: still running. Stop it: " + a.Layout.CLI() + " awake:stop (or system:stop --awake=stop)")
	}
}
