package commands

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/listener"
	"github.com/mrmacsi/any-loop/internal/waiter"
)

// loopStaleAfter: a wait that ended longer ago than this is not a running
// loop, so the Stop hook leaves the session alone.
const loopStaleAfter = 12 * time.Hour

// HookStop is hook:stop, run by the agent host's Stop hook at the end of
// every agent turn. While the loop is open and no poll:run is waiting it
// blocks the stop and tells the agent to start waiting again, so a Telegram
// message can never sit unanswered because the agent forgot to.
type HookStop struct{ A *app.App }

func (HookStop) Name() string { return "hook:stop" }
func (HookStop) Description() string {
	return "Stop hook: keeps the agent waiting for messages while the loop is open (installed by system:start)."
}
func (HookStop) Usage() string { return "tether hook:stop  (reads the hook's JSON on stdin)" }

func (c HookStop) Run(in cli.Input, o cli.IO) int {
	var payload struct {
		Active bool `json:"stop_hook_active"`
	}
	if o.Stdin != nil {
		raw, _ := io.ReadAll(io.LimitReader(o.Stdin, 1<<20))
		json.Unmarshal(raw, &payload)
	}
	if payload.Active {
		return cli.OK // already sent back once: never loop forever
	}
	if reason := c.blockReason(time.Now()); reason != "" {
		out, _ := json.Marshal(map[string]string{"decision": "block", "reason": reason})
		o.Line(string(out))
	}
	return cli.OK
}

// blockReason is why the agent must not stop now, or "" to let it stop.
func (c HookStop) blockReason(now time.Time) string {
	rt := c.A.Layout.RuntimeDir()
	m, ok := waiter.Read(waiter.File(rt, c.A.Store.Path))
	if !ok || m.Waiting(waiter.Alive) {
		return ""
	}
	if !waiter.Open(m, stopTime(rt), now, loopStaleAfter) {
		return ""
	}
	return "Tether loop: nothing is waiting for Telegram messages now, so the next message would go unanswered. " +
		"Before ending this turn, start `" + c.A.Layout.CLI() + " poll:run` again in the background (run_in_background). " +
		"If this session is not the tether loop, or the loop was closed on purpose, just stop again."
}

// stopTime is when system:stop last stopped the coder listener, or zero.
func stopTime(runtimeDir string) time.Time {
	info, err := os.Stat(listener.StopFileFor(runtimeDir, "coder"))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// HookInstall is hook:install on|off|status: the Stop hook in the project's
// .claude/settings.local.json (personal, never committed).
type HookInstall struct{ A *app.App }

func (HookInstall) Name() string { return "hook:install" }
func (HookInstall) Description() string {
	return "Add or remove the Stop hook that keeps the agent waiting for messages (on|off|status)."
}
func (HookInstall) Usage() string { return "tether hook:install [on|off|status]" }

func (c HookInstall) Run(in cli.Input, o cli.IO) int {
	file := hookSettingsFile(c.A)
	arg := "on"
	if p := in.Positionals(); len(p) > 0 {
		arg = p[0]
	}
	switch strings.ToLower(arg) {
	case "on":
		changed, err := setStopHook(file, stopHookCommand(), true)
		if err != nil {
			o.Line("Stop hook: could not update " + file + ": " + err.Error())
			return cli.Error
		}
		if changed {
			o.Line("Stop hook: on (" + file + "). Restart the agent session to load it.")
		} else {
			o.Line("Stop hook: already on.")
		}
	case "off":
		if _, err := setStopHook(file, stopHookCommand(), false); err != nil {
			o.Line("Stop hook: could not update " + file + ": " + err.Error())
			return cli.Error
		}
		o.Line("Stop hook: off.")
	case "status":
		if hasStopHook(file) {
			o.Line("Stop hook: on (" + file + ").")
		} else {
			o.Line("Stop hook: off. Turn it on with: tether hook:install on")
		}
	default:
		o.Line("Usage: " + c.Usage())
		return cli.Error
	}
	return cli.OK
}

func hookSettingsFile(a *app.App) string {
	return filepath.Join(a.Layout.Root, ".claude", "settings.local.json")
}

// stopHookCommand runs this tether binary; forward slashes work in every
// shell the host may use, Windows included.
func stopHookCommand() string {
	exe := selfExe()
	if exe == "" {
		exe = "tether"
	}
	return `"` + filepath.ToSlash(exe) + `" hook:stop`
}

// isOurs matches any tether hook:stop command, whatever binary path it has.
func isOurs(cmd string) bool { return strings.HasSuffix(strings.TrimSpace(cmd), " hook:stop") }

func hasStopHook(file string) bool {
	settings, _ := readSettings(file)
	for _, group := range stopGroups(settings) {
		for _, h := range groupHooks(group) {
			if isOurs(str(h["command"])) {
				return true
			}
		}
	}
	return false
}

// setStopHook adds (on) or removes (off) the Stop hook, keeping every other
// setting and hook. It reports whether the file changed.
func setStopHook(file, command string, on bool) (bool, error) {
	settings, err := readSettings(file)
	if err != nil {
		return false, err
	}
	var groups []any
	found := false
	for _, g := range stopGroups(settings) {
		group, _ := g.(map[string]any)
		var keep []any
		for _, h := range groupHooks(group) {
			if isOurs(str(h["command"])) {
				if on && !found && str(h["command"]) == command {
					found = true
					keep = append(keep, h)
				}
				continue
			}
			keep = append(keep, h)
		}
		if len(keep) > 0 {
			group["hooks"] = keep
			groups = append(groups, group)
		}
	}
	if on && !found {
		groups = append(groups, map[string]any{"hooks": []any{map[string]any{"type": "command", "command": command}}})
	}
	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}
	if len(groups) > 0 {
		hooks["Stop"] = groups
	} else {
		delete(hooks, "Stop")
	}
	if len(hooks) > 0 {
		settings["hooks"] = hooks
	} else {
		delete(settings, "hooks")
	}
	out, _ := json.MarshalIndent(settings, "", "  ")
	out = append(out, '\n')
	if old, err := os.ReadFile(file); err == nil && string(old) == string(out) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return false, err
	}
	return true, os.WriteFile(file, out, 0o644)
}

// readSettings loads the settings file; a missing file is empty settings, a
// broken one is an error (never overwritten).
func readSettings(file string) (map[string]any, error) {
	raw, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	settings := map[string]any{}
	if strings.TrimSpace(string(raw)) == "" {
		return settings, nil
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, err
	}
	return settings, nil
}

func stopGroups(settings map[string]any) []any {
	hooks, _ := settings["hooks"].(map[string]any)
	groups, _ := hooks["Stop"].([]any)
	return groups
}

func groupHooks(group any) []map[string]any {
	g, _ := group.(map[string]any)
	list, _ := g["hooks"].([]any)
	var out []map[string]any
	for _, h := range list {
		if m, ok := h.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func str(v any) string { s, _ := v.(string); return s }
