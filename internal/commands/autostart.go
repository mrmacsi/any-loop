package commands

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/autostart"
	"github.com/mrmacsi/any-loop/internal/cli"
)

// SystemAutostart is system:autostart (alias: tether autostart).
type SystemAutostart struct{ A *app.App }

func (SystemAutostart) Name() string { return "system:autostart" }
func (SystemAutostart) Description() string {
	return "Start the listener and mouse mover by themselves at login (on|off|status)."
}
func (SystemAutostart) Usage() string { return "./tether system:autostart [on|off|status]" }

func autostartEntry(a *app.App) autostart.Entry {
	home, _ := os.UserHomeDir()
	path := os.Getenv("PATH")
	if runtime.GOOS == "darwin" {
		// Login items start with a bare PATH; keep the usual tool folders.
		path = strings.Trim(path+":/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin", ":")
	}
	return autostart.Entry{
		GOOS: runtime.GOOS,
		Exe:  selfExe(),
		Root: a.Layout.Root,
		Log:  filepath.Join(a.Layout.LogsDir(), "autostart.log"),
		Home: home,
		Path: path,
		Run:  autostart.ExecRun,
	}
}

func (c SystemAutostart) Run(in cli.Input, o cli.IO) int {
	e := autostartEntry(c.A)
	action := "status"
	if p := in.Positionals(); len(p) > 0 {
		action = strings.ToLower(p[0])
	}
	switch action {
	case "on", "enable":
		if e.GOOS == "windows" && !in.Has("yes") {
			o.Line("Warning: Microsoft Defender may treat this as malware and quarantine tether.exe.")
			o.Line("A program that takes commands over the internet (Telegram) and adds itself to")
			o.Line("sign-in looks like a remote-access trojan to it, and tether is not code-signed.")
			o.Line("If you still want it: tether autostart on --yes")
			return cli.Error
		}
		if err := e.Enable(); err != nil {
			o.Error("Autostart: could not turn it on: " + err.Error())
			return cli.Error
		}
		o.Line("Autostart: ON. At every login this runs: tether start")
		o.Line("  (listener + mouse mover, for " + c.A.Layout.Root + ")")
		o.Line("  Registered as: " + e.Describe())
		o.Line("  Log: " + e.Log)
		o.Line("  Turn it off: tether autostart off")
		return cli.OK
	case "off", "disable":
		if err := e.Disable(); err != nil {
			o.Error("Autostart: could not turn it off: " + err.Error())
			return cli.Error
		}
		o.Line("Autostart: OFF. Nothing starts at login any more (what runs now keeps running).")
		return cli.OK
	case "status":
		if e.Enabled() {
			o.Line("Autostart: ON (" + e.Describe() + ").")
		} else {
			o.Line("Autostart: OFF. Turn it on: tether autostart on")
		}
		return cli.OK
	}
	o.Error("Usage: " + c.Usage())
	return cli.Error
}
