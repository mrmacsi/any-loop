package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/listener"
	"github.com/mrmacsi/any-loop/internal/status"
	"github.com/mrmacsi/any-loop/internal/tasks"
)

// statusCard is the @status reply: everything about this computer's tether
// in one message. listenerState says how the listener is (the listener
// itself knows its uptime; the CLI only whether it runs).
func statusCard(a *app.App, listenerState string) string {
	now := time.Now()
	host, _ := os.Hostname()
	host = strings.TrimSuffix(host, ".local")
	osName := map[string]string{"darwin": "macOS", "windows": "Windows", "linux": "Linux"}[runtime.GOOS]
	if osName == "" {
		osName = runtime.GOOS
	}
	version := a.Version
	if version == "" {
		version = "dev"
	}
	var lines []string
	add := func(label, value string) { lines = append(lines, label+": "+value) }
	lines = append(lines, fmt.Sprintf("Status of %s (%s %s), tether %s", host, osName, runtime.GOARCH, version))

	watchdog := "watchdog on"
	if !watchdogEnabled(a) {
		watchdog = "watchdog off"
	}
	add("Listener", listenerState+", "+watchdog)
	if len(daemonsFor(a).Awakes()) > 0 {
		add("Mouse mover", "running")
	} else if awakeEnabled(a) {
		add("Mouse mover", "not running (start: tether awake:start)")
	} else {
		add("Mouse mover", "off (TETHER_AWAKE=0)")
	}

	doc, err := a.Store.Read()
	if err != nil {
		doc = jsonx.NewObject()
	}
	agent := "never seen"
	if coder := agentsCoder(doc); coder != nil {
		if t, err := time.Parse(time.RFC3339, coder.String("last_seen")); err == nil {
			agent = "last polled " + status.Ago(now, t)
		}
	}
	if s := doc.String("status"); s != "" {
		agent += ", " + s
	}
	add("Agent", agent)

	queue, _ := doc.Get("tasks")
	active, pending := "", 0
	for _, t := range tasks.Normalize(queue) {
		switch t.String("status") {
		case "pending":
			pending++
		default:
			if active == "" {
				active = status.Clip(t.String("description"), 70)
			}
		}
	}
	if active == "" {
		active = "none"
	}
	add("Working on", fmt.Sprintf("%s (%d queued)", active, pending))
	finished := listener.ReadFinished(filepath.Join(a.Layout.RuntimeDir(), "finished_tasks.json"))
	if n := len(finished); n > 0 {
		if rec, ok := finished[n-1].(*jsonx.Object); ok {
			when := rec.String("completed_at")
			if when == "" {
				when = rec.String("ended_at")
			}
			last := status.Clip(rec.String("description"), 70)
			if t, err := time.Parse(time.RFC3339, when); err == nil {
				last += ", " + status.Ago(now, t)
			}
			add("Last done", last)
		}
	}

	add("Battery", status.ReadBattery().String())
	add("Disk", status.ReadDisk(a.Layout.Root).String())
	add("Git", status.ReadGit(a.Layout.Root).String())
	if autostartEntry(a).Enabled() {
		add("Autostart", "on")
	} else {
		add("Autostart", "off")
	}
	return strings.Join(lines, "\n")
}

func agentsCoder(doc *jsonx.Object) *jsonx.Object {
	agents := doc.Object("agents")
	if agents == nil {
		return nil
	}
	return agents.Object("coder")
}

// SystemStatus is system:status (alias: tether status): the @status card
// in the terminal.
type SystemStatus struct{ A *app.App }

func (SystemStatus) Name() string { return "system:status" }
func (SystemStatus) Description() string {
	return "One-screen status: listener, mouse mover, agent, task, battery, disk, git, autostart (same as @status in Telegram)."
}
func (SystemStatus) Usage() string { return "./tether system:status" }

func (c SystemStatus) Run(in cli.Input, o cli.IO) int {
	state := "not running (start: tether system:start)"
	if len(daemonsFor(c.A).MainListeners()) > 0 || listenerAlive(c.A, "coder") {
		state = "running"
	}
	o.Line(statusCard(c.A, state))
	return cli.OK
}
