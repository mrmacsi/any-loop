package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/daemons"
	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/listener"
	"github.com/mrmacsi/any-loop/internal/notifier"
)

func daemonsFor(a *app.App) daemons.Daemons {
	container, _ := a.Env.Get("TETHER_APP_CONTAINER")
	return daemons.New(a.Layout.CodeDir, container)
}

// selfExe is this binary, used to spawn listeners that need no PHP.
func selfExe() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		return real
	}
	return exe
}

// SystemPreflight is system:preflight.
type SystemPreflight struct{ A *app.App }

func (SystemPreflight) Name() string { return "system:preflight" }
func (SystemPreflight) Description() string {
	return "Pre-start check: layout, .tether path, Telegram env vars, writable runtime/logs (--json)."
}
func (SystemPreflight) Usage() string { return "php .tether/tether system:preflight [--json]" }

func (c SystemPreflight) Run(in cli.Input, o cli.IO) int {
	l := c.A.Layout
	root, tool := l.Root, l.StateDir
	if real, err := filepath.EvalSymlinks(tool); err == nil {
		tool = real
	}
	mode := "installed"
	if tool == root {
		mode = "standalone"
	}
	type problem struct{ problem, fix string }
	var problems []problem

	// The program is tether, or tether.exe on Windows.
	entry := filepath.Join(l.CodeDir, "tether")
	entryOK := isRegular(entry) || isRegular(entry+".exe")
	if !entryOK {
		fix := "open the agent session in the project root that contains " + l.RelDir() + "/"
		if mode == "standalone" {
			fix = "install tether into your project instead: run the install command from the project root (see README \"Install\")"
		}
		problems = append(problems, problem{entry + " not found", fix})
	}

	_, token := c.A.Env.Get("TELEGRAM_BOT_TOKEN")
	_, chat := c.A.Env.Get("TELEGRAM_CHAT_ID")
	var missing []string
	if !token {
		missing = append(missing, "TELEGRAM_BOT_TOKEN")
	}
	if !chat {
		missing = append(missing, "TELEGRAM_CHAT_ID")
	}
	if len(missing) > 0 {
		problems = append(problems, problem{strings.Join(missing, " and ") + " missing", "add TELEGRAM_BOT_TOKEN=... and TELEGRAM_CHAT_ID=... to " + root + "/.env"})
	}

	dirs := map[string]bool{}
	for _, name := range []string{"runtime", "logs"} {
		dir := filepath.Join(tool, name)
		ok := writableOrCreatable(dir)
		dirs[name] = ok
		if !ok {
			problems = append(problems, problem{dir + " is not writable or creatable", "make " + tool + " writable for the current user (e.g. chmod -R u+w " + tool + ")"})
		}
	}
	healthy := len(problems) == 0
	setWord := func(ok bool) string {
		if ok {
			return "set"
		}
		return "missing"
	}

	if in.Has("json") {
		list := []any{}
		for _, p := range problems {
			list = append(list, jsonx.NewObject().Set("problem", p.problem).Set("fix", p.fix))
		}
		printJSON(o, jsonx.NewObject().
			Set("healthy", healthy).
			Set("mode", mode).
			Set("root", root).
			Set("tool_dir", tool).
			Set("tether_entry", entryOK).
			Set("telegram_bot_token", setWord(token)).
			Set("telegram_chat_id", setWord(chat)).
			Set("runtime_writable", dirs["runtime"]).
			Set("logs_writable", dirs["logs"]).
			Set("problems", list))
		return exitFor(healthy)
	}

	o.Line("== Tether preflight ==")
	o.Line("mode=" + mode)
	o.Line("root=" + root)
	o.Line("tool_dir=" + tool)
	found := "missing"
	if entryOK {
		found = "found"
	}
	o.Line("cli: " + l.CLI() + " (" + found + ")")
	o.Line("TELEGRAM_BOT_TOKEN: " + setWord(token))
	o.Line("TELEGRAM_CHAT_ID: " + setWord(chat))
	o.Line("runtime dir: " + writableWord(dirs["runtime"]))
	o.Line("logs dir: " + writableWord(dirs["logs"]))
	for _, p := range problems {
		o.Line("")
		o.Line("PROBLEM: " + p.problem)
		o.Line("FIX: " + p.fix)
	}
	o.Line("")
	if healthy {
		o.Line("Result: READY")
	} else {
		o.Line("Result: NOT READY")
	}
	return exitFor(healthy)
}

func writableWord(ok bool) string {
	if ok {
		return "writable"
	}
	return "NOT writable"
}

func exitFor(ok bool) int {
	if ok {
		return cli.OK
	}
	return cli.Error
}

// writableOrCreatable: the dir is writable, or its nearest existing ancestor is.
func writableOrCreatable(dir string) bool {
	for {
		if _, err := os.Stat(dir); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	probe, err := os.CreateTemp(dir, ".tether-write-test-*")
	if err != nil {
		return false
	}
	probe.Close()
	os.Remove(probe.Name())
	return true
}

func isRegular(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// SystemStart is system:start.
type SystemStart struct{ A *app.App }

func (SystemStart) Name() string { return "system:start" }
func (SystemStart) Description() string {
	return "Bootstrap (any OS): preflight, ensure the Telegram listener runs, print tasks + unread. Idempotent."
}
func (SystemStart) Usage() string { return "php .tether/tether system:start" }

func (c SystemStart) Run(in cli.Input, o cli.IO) int {
	if SystemPreflight(c).Run(cli.ParseInput(nil), o) != cli.OK {
		o.Line("PREFLIGHT FAILED — fix the above, then re-run the kickoff.")
		return cli.Error
	}
	for _, dir := range []string{c.A.Layout.LogsDir(), c.A.Layout.RuntimeDir()} {
		os.MkdirAll(dir, 0o775)
	}
	if created, _ := channel.Ensure(c.A.Store.Path); created {
		o.Line("Channel: created " + c.A.Store.Path + ".")
	}
	// A new session: an @close from an earlier one must not end it.
	c.A.Store.Mutate(func(d *jsonx.Object) error {
		channel.StartSession(d)
		return nil
	})

	o.Line("== Tether bootstrap ==")
	o.Line("")
	o.Line("== HARD CONSTRAINTS (non-negotiable) ==")
	o.Line("  1. Subagents — FORBIDDEN. Never invoke the host subagent tool (Task/Agent/spawn).")
	o.Line("     Not the same as tether tasks (tether task:* is fine). Do all search/read yourself.")
	o.Line("  2. AskQuestion tool — FORBIDDEN. Ask ONLY via questions_for_user in the tether.")
	o.Line("  3. NEVER deploy or run destructive actions without explicit permission.")
	o.Line("  4. Channel writes go through 'tether state:write' over stdin (no temp files, no blind overwrite).")
	o.Line("  5. TELEGRAM ONLY: never respond in the desktop chat (no replies, heartbeats, recaps or summaries).")
	o.Line("")

	d := daemonsFor(c.A)
	ok := c.ensureMain(d, o)
	if c.coachEnabled() {
		ok = c.ensureCoach(d, o) && ok
	}
	// The mouse mover runs on the host (it needs the screen) and never
	// fails the start: tether works without it.
	if awakeEnabled(c.A) {
		startAwake(c.A, d, awakeArgs(c.A, nil), o)
	} else {
		o.Line("Awake: off (TETHER_AWAKE=0 in .env).")
	}

	// The Stop hook keeps the agent waiting for messages between tasks.
	if changed, err := setStopHook(hookSettingsFile(c.A), stopHookCommand(), true); err != nil {
		o.Line("Stop hook: could not install (" + err.Error() + "); run tether hook:install on.")
	} else if changed {
		o.Line("Stop hook: installed in .claude/settings.local.json (keeps the agent waiting for messages).")
	}

	o.Line("")
	o.Line("== Tasks ==")
	Task{A: c.A, Sub: "list"}.Run(cli.ParseInput(nil), o)
	o.Line("")
	o.Line("== Unread messages ==")
	InboxRead{c.A}.Run(cli.ParseInput([]string{"--peek"}), o)
	o.Line("")
	o.Line("Ready. Begin the poll loop per " + c.A.Layout.Path("docs/coder-polling.md") + " (never stop polling).")
	return exitFor(ok)
}

func (c SystemStart) report(ok bool, success string, o cli.IO) bool {
	if ok {
		o.Line(success)
	} else {
		o.Line("Listener: FAILED to start - see logs/listen.log, or run system:doctor.")
	}
	return ok
}

func (c SystemStart) ensureMain(d daemons.Daemons, o cli.IO) bool {
	if d.ContainerRunning() {
		if d.ContainerMainListenerRunning() {
			o.Line("Listener: already running in the container.")
			return true
		}
		return c.report(d.SpawnInContainer(c.A.Layout.CLI(), []string{"system:listen"}, nil), "Listener: started in the container.", o)
	}
	if len(d.MainListeners()) > 0 {
		o.Line("Listener: already running on host.")
		return true
	}
	// The listener writes listen.log itself; its raw stdout/stderr go elsewhere
	// so every line is not logged twice.
	err := daemons.SpawnOnHost(selfExe(), []string{"system:listen"}, filepath.Join(c.A.Layout.LogsDir(), "listen.out.log"), nil)
	return c.report(err == nil, "Listener: started on host.", o)
}

func (c SystemStart) coachEnabled() bool {
	role, _ := c.A.Env.Get("TETHER_ROLE")
	_, token := c.A.Env.Get("TELEGRAM_COACH_BOT_TOKEN")
	_, chat := c.A.Env.Get("TELEGRAM_COACH_CHAT_ID")
	return role == "coach" && token && chat
}

func (c SystemStart) ensureCoach(d daemons.Daemons, o cli.IO) bool {
	channelFile, _ := c.A.Env.Get("TETHER_CHANNEL_FILE")
	offsetFile, _ := c.A.Env.Get("TETHER_OFFSET_FILE")
	seed := func(file string) {
		path := c.A.Layout.Resolve(file)
		if created, _ := channel.Ensure(path); created {
			o.Line("Coach: seeded channel file (" + path + ").")
		}
	}
	if d.ContainerRunning() {
		if d.ContainerCoachListenerRunning() {
			o.Line("Coach listener: already running in the container.")
			return true
		}
		if channelFile == "" {
			seed(filepath.Join(c.A.Layout.CodeDir, "coach_channel.json"))
		} else {
			seed(channelFile)
		}
		env := map[string]string{
			"TETHER_CHANNEL_FILE": orDefault(channelFile, c.A.Layout.Path("coach_channel.json")),
			"TETHER_OFFSET_FILE":  orDefault(offsetFile, c.A.Layout.Path("runtime/telegram_offset_coach.txt")),
		}
		return c.report(d.SpawnInContainer(c.A.Layout.CLI(), []string{"system:listen", "--role=coach"}, env), "Coach listener: started in the container.", o)
	}
	if len(d.CoachListeners()) > 0 {
		o.Line("Coach listener: already running on host.")
		return true
	}
	if channelFile == "" {
		channelFile = filepath.Join(c.A.Layout.CodeDir, "coach_channel.json")
	}
	seed(channelFile)
	env := map[string]string{
		"TETHER_CHANNEL_FILE": channelFile,
		"TETHER_OFFSET_FILE":  orDefault(offsetFile, filepath.Join(c.A.Layout.RuntimeDir(), "telegram_offset_coach.txt")),
	}
	err := daemons.SpawnOnHost(selfExe(), []string{"system:listen", "--role=coach"}, filepath.Join(c.A.Layout.LogsDir(), "listen-coach.log"), env)
	return c.report(err == nil, "Coach listener: started on host.", o)
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// SystemStop is system:stop.
type SystemStop struct{ A *app.App }

func (SystemStop) Name() string { return "system:stop" }
func (SystemStop) Description() string {
	return "Teardown (any OS): stop the listeners + auto-respond (container and host) and verify. [--coach] Asks about the mouse mover in a terminal; --awake=stop|keep decides."
}
func (SystemStop) Usage() string {
	return "php .tether/tether system:stop [--coach] [--awake=stop|keep]"
}

func (c SystemStop) Run(in cli.Input, o cli.IO) int {
	coachOnly := in.Has("coach")
	if coachOnly {
		o.Line("== Tether stop (coach only) ==")
	} else {
		o.Line("== Tether stop ==")
	}
	stopped, left := stopDaemons(c.A, coachOnly, &o)
	if !coachOnly {
		// The session ends here: an unconsumed @close must not outlive it.
		c.A.Store.Mutate(func(d *jsonx.Object) error {
			channel.DisarmClose(d, "disarmed_at_stop")
			return nil
		})
	}
	if len(stopped) == 0 {
		o.Line("No host daemon was running.")
	} else {
		o.Line("Stopped host daemon(s): " + daemons.Describe(stopped) + ".")
	}
	if !coachOnly {
		stopAwakeOnStop(c.A, daemonsFor(c.A), in, o)
		removePresence(c.A, o)
	}
	if len(left) == 0 {
		o.Line("host: stopped")
		return cli.OK
	}
	o.Line("host: still running (" + daemons.Describe(left) + ")")
	return cli.Error
}

// stopDaemons stops the container and host daemons and reports what is left.
func stopDaemons(a *app.App, coachOnly bool, o *cli.IO) ([]int, []int) {
	d := daemonsFor(a)
	// Tell the watchdogs this stop is on purpose, so they stay down.
	listener.MarkStopped(a.Layout.RuntimeDir(), "coach")
	if !coachOnly {
		listener.MarkStopped(a.Layout.RuntimeDir(), "coder")
	}
	if d.ContainerRunning() {
		ok := d.StopInContainer(coachOnly)
		if o != nil {
			if ok {
				o.Line("Stopped daemon(s) in the container.")
			} else {
				o.Line("No container daemon was running.")
			}
		}
	}
	stopped := d.Stop(coachOnly)
	os.Remove(filepath.Join(a.Layout.RuntimeDir(), "coach_listener.pid"))

	var remaining map[int]string
	for i := 0; i < 10; i++ { // give killed processes a moment to exit
		time.Sleep(100 * time.Millisecond)
		if coachOnly {
			remaining = d.CoachListeners()
		} else {
			remaining = d.HostDaemons()
		}
		if len(remaining) == 0 {
			break
		}
	}
	var left []int
	for pid := range remaining {
		left = append(left, pid)
	}
	return stopped, left
}

// SystemDoctor is system:doctor.
type SystemDoctor struct{ A *app.App }

func (SystemDoctor) Name() string { return "system:doctor" }
func (SystemDoctor) Description() string {
	return "Comms health-check: listener processes, bot reachability, inbound freshness, pending polls (--json)."
}
func (SystemDoctor) Usage() string { return "php .tether/tether system:doctor [--json]" }

var errorLine = regexp.MustCompile(`(?i)poll failed|error`)

func (c SystemDoctor) Run(in cli.Input, o cli.IO) int {
	d := daemonsFor(c.A)
	inContainer := d.ContainerRunning()
	detect := func(coach bool) []any {
		if inContainer {
			running := d.ContainerMainListenerRunning()
			label := "coder listener (container)"
			if coach {
				running, label = d.ContainerCoachListenerRunning(), "coach listener (container)"
			}
			if running {
				return []any{label}
			}
			return []any{}
		}
		procs := d.MainListeners()
		if coach {
			procs = d.CoachListeners()
		}
		out := []any{}
		for _, args := range procs {
			out = append(out, args)
		}
		return out
	}
	coder, coach := detect(false), detect(true)
	if len(coder) == 0 && listenerAlive(c.A, "coder") {
		coder = []any{"coder listener (fresh heartbeat)"}
	}
	if len(coach) == 0 && listenerAlive(c.A, "coach") {
		coach = []any{"coach listener (fresh heartbeat)"}
	}
	coderUp := len(coder) > 0

	botOK, botName, botErr := false, "", ""
	if creds, err := c.A.Credentials("coder"); err != nil {
		botErr = err.Error()
	} else if resp, err := c.A.Telegram(creds.Token).Call(context.Background(), "getMe", nil, 15*time.Second); err != nil {
		botErr = err.Error()
	} else {
		apiOK, _ := resp.Body["ok"].(bool)
		botOK = resp.OK && apiOK
		if res, ok := resp.Result().(map[string]any); ok {
			botName, _ = res["username"].(string)
		}
		if !botOK {
			botErr = fmt.Sprintf("getMe HTTP %d", resp.Status)
		}
	}

	offset := any(nil)
	if raw, err := os.ReadFile(c.A.Layout.OffsetFile(c.A.Env.Get)); err == nil {
		offset = strings.TrimSpace(string(raw))
	}

	lastLog, recentErrors := any(nil), 0
	if tail := tailLines(filepath.Join(c.A.Layout.LogsDir(), "listen.log"), 40); len(tail) > 0 {
		lastLog = tail[len(tail)-1]
		for _, l := range tail {
			if errorLine.MatchString(l) {
				recentErrors++
			}
		}
	}

	answered, pending := 0, []any{}
	state := notifier.LoadPollState(filepath.Join(c.A.Layout.RuntimeDir(), "poll_state.json"))
	for _, id := range state.Keys() {
		meta := state.Object(id)
		if meta == nil {
			continue
		}
		if meta.Bool("answered") {
			answered++
		} else {
			qid := "?"
			if v, ok := meta.Get("question_id"); ok && v != nil {
				qid = scalar(v)
			}
			pending = append(pending, "Q"+qid)
		}
	}
	healthy := coderUp && botOK

	if in.Has("json") {
		nullable := func(s string) any {
			if s == "" {
				return nil
			}
			return s
		}
		printJSON(o, jsonx.NewObject().
			Set("healthy", healthy).
			Set("coder_listener_up", coderUp).
			Set("coder_listener_procs", coder).
			Set("coach_listener_up", len(coach) > 0).
			Set("bot_reachable", botOK).
			Set("bot_username", nullable(botName)).
			Set("bot_error", nullable(botErr)).
			Set("offset", offset).
			Set("last_log", lastLog).
			Set("recent_errors", recentErrors).
			Set("polls_answered", answered).
			Set("polls_pending", pending))
		return exitFor(healthy)
	}

	mark := func(ok bool) string {
		if ok {
			return "OK "
		}
		return "FAIL"
	}
	o.Line("== Tether comms doctor ==")
	o.Line("[" + mark(coderUp) + "] Coder listener (consumes messages + poll votes)")
	if !coderUp {
		o.Line("       -> DOWN. Run: " + c.A.Layout.CLI() + " system:start   (it (re)starts the coder listener)")
	}
	if len(coach) > 0 {
		o.Line("[OK ] Coach listener")
	} else {
		o.Line("[-- ] Coach listener (not running / not configured)")
	}
	if creds, err := c.A.Credentials("coder"); err == nil {
		ownerEnv, _ := c.A.Env.Get("TELEGRAM_OWNER_ID")
		if owners := listener.Owners(ownerEnv, creds.ChatID); owners != nil {
			o.Line("[OK ] Owner lock (only your Telegram account can give orders)")
		} else {
			o.Line("[!! ] Owner lock OFF (group chat: set TELEGRAM_OWNER_ID=<your user id> in .env)")
		}
	}
	if len(d.Awakes()) > 0 {
		o.Line("[OK ] Awake (mouse mover)")
	} else {
		o.Line("[-- ] Awake (mouse mover not running; start: " + c.A.Layout.CLI() + " awake:start)")
	}
	if autostartEntry(c.A).Enabled() {
		o.Line("[OK ] Autostart at login")
	} else {
		o.Line("[-- ] Autostart at login off (turn on: tether autostart on)")
	}
	bot := "[" + mark(botOK) + "] Coder bot reachable"
	if botName != "" {
		bot += " (@" + botName + ")"
	}
	if botErr != "" {
		bot += " — " + botErr
	}
	o.Line(bot)
	o.Line(fmt.Sprintf("     offset=%s; recent_errors=%d", scalar(offset), recentErrors))
	if lastLog != nil {
		o.Line("     last log: " + lastLog.(string))
	}
	polls := fmt.Sprintf("     polls: %d answered, %d pending", answered, len(pending))
	if len(pending) > 0 {
		parts := make([]string, len(pending))
		for i, p := range pending {
			parts[i] = p.(string)
		}
		polls += " (" + strings.Join(parts, ", ") + ")"
	}
	o.Line(polls)
	o.Line("")
	if healthy {
		o.Line("Result: HEALTHY")
	} else {
		o.Line("Result: UNHEALTHY")
	}
	return exitFor(healthy)
}

// listenerAlive: the listener's heartbeat file is under 120 s old.
func listenerAlive(a *app.App, role string) bool {
	raw, err := os.ReadFile(filepath.Join(a.Layout.RuntimeDir(), "listener-"+role+".alive"))
	if err != nil {
		return false
	}
	var ts int64
	if _, err := fmt.Sscan(strings.TrimSpace(string(raw)), &ts); err != nil {
		return false
	}
	return time.Now().Unix()-ts <= 120
}

// tailLines returns the last n non-blank lines, reading only the file's end.
func tailLines(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	start := st.Size() - 16384
	if start < 0 {
		start = 0
	}
	buf := make([]byte, st.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && len(buf) == 0 {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(string(buf), "\r\n", "\n"), "\n")
	if len(lines) > n+1 {
		lines = lines[len(lines)-(n+1):]
	}
	var out []string
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// removePresence takes this machine off the pinned "Devices online" message
// (machine mode only), so the count drops as soon as it stops.
func removePresence(a *app.App, o cli.IO) {
	machine := a.Machine()
	if machine == "" {
		return
	}
	creds, err := a.Credentials("coder")
	if err != nil {
		return
	}
	p := listener.Presence{Client: a.Telegram(creds.Token), ChatID: creds.ChatID, Machine: machine}
	if err := p.Update(context.Background(), true); err != nil {
		o.Line("Devices message: could not remove " + machine + " (" + err.Error() + ").")
		return
	}
	o.Line("Devices message: " + machine + " removed.")
}
