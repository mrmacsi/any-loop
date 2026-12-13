package commands

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/daemons"
	"github.com/mrmacsi/any-loop/internal/proc"
	"github.com/mrmacsi/any-loop/internal/update"
)

const releaseRepo = "mrmacsi/any-loop"

// SystemUpdate is system:update (also `tether update`).
type SystemUpdate struct{ A *app.App }

func (SystemUpdate) Name() string { return "system:update" }
func (SystemUpdate) Description() string {
	return "Update tether in place to the latest release (program + docs; keeps .env, messages, tasks, logs). [--check] [--version=vX.Y.Z]"
}
func (SystemUpdate) Usage() string {
	return "php .tether/tether system:update [--check] [--version=vX.Y.Z]"
}

func (c SystemUpdate) source() update.Source {
	api, _ := c.A.Env.Get("TETHER_UPDATE_API")
	dl, _ := c.A.Env.Get("TETHER_UPDATE_DOWNLOAD")
	return update.Source{
		Repo:     releaseRepo,
		API:      orDefault(api, "https://api.github.com"),
		Download: orDefault(dl, "https://github.com"),
		GOOS:     runtime.GOOS,
		GOARCH:   runtime.GOARCH,
	}
}

func (c SystemUpdate) Run(in cli.Input, o cli.IO) int {
	dir := c.A.Layout.CodeDir
	_, err := os.Stat(filepath.Join(dir, "go.mod"))
	sourceCheckout := err == nil
	src := c.source()
	current := c.A.Version
	tag := in.Flag("version", "")
	if tag == "" {
		var err error
		if tag, err = src.LatestTag(); err != nil {
			o.Line("Update failed: " + err.Error())
			return cli.Error
		}
	}
	if in.Has("check") || firstArg(in) == "check" {
		if update.Newer(tag, current) {
			o.Line("Update available: tether " + current + " -> " + tag + ". Run: " + c.A.Layout.CLI() + " update")
		} else {
			o.Line("Up to date: tether " + current + " (latest release " + tag + ").")
		}
		return cli.OK
	}
	if tag == current {
		o.Line("Already up to date (tether " + current + ").")
		return cli.OK
	}
	if sourceCheckout {
		o.Line("This is a source checkout (go.mod here): update it with git pull, then go build -o tether ./cmd/tether.")
		return cli.Error
	}

	o.Line("Downloading tether " + tag + " (" + src.Asset() + ") ...")
	rel, err := src.Fetch(tag)
	if err != nil {
		o.Line("Update failed: " + err.Error())
		return cli.Error
	}

	d := daemonsFor(c.A)
	listenerWasUp := len(d.MainListeners()) > 0
	awakeWasUp := len(d.Awakes()) > 0

	if err := rel.Install(dir, runtime.GOOS); err != nil {
		o.Line("Update failed: " + err.Error())
		return cli.Error
	}
	o.Line("Updated tether " + current + " -> " + tag + ". Kept .env, messages, tasks, logs and settings.")

	// Restart what was running so it uses the new program.
	exe := filepath.Join(dir, "tether")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	logs := c.A.Layout.LogsDir()
	if listenerWasUp {
		stopDaemons(c.A, false, nil)
		if err := daemons.SpawnOnHost(exe, []string{"system:listen"}, filepath.Join(logs, "listen.out.log"), nil); err != nil {
			o.Line("Listener: could not restart it (" + err.Error() + "). Run: " + c.A.Layout.CLI() + " start")
		} else {
			o.Line("Listener: restarted on the new version.")
		}
	}
	if awakeWasUp {
		d.StopAwake()
		args := append([]string{"awake:run"}, awakeArgs(c.A, nil)...)
		if err := daemons.SpawnOnHost(exe, args, filepath.Join(logs, "awake.out.log"), nil); err != nil {
			o.Line("Awake: could not restart it (" + err.Error() + "). Run: " + c.A.Layout.CLI() + " awake")
		} else {
			o.Line("Awake: restarted on the new version.")
		}
	}
	// The new program sets up what it needs itself (the Stop hook), then
	// shows the status card, so one command covers the whole update.
	for _, args := range [][]string{{"hook:install", "on"}, {"system:status"}} {
		cmd := proc.Command(exe, args...)
		cmd.Stdout, cmd.Stderr = o.Stdout, o.Stderr
		cmd.Run()
	}
	o.Line("If an agent is running, tell it: Read " + c.A.Layout.Path("docs/boot.coder.md") + " and do exactly what it says. (the docs may have changed)")
	return cli.OK
}
