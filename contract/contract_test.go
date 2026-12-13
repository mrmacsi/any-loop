// Package contract holds the behaviour contract for the tether CLI: scripted
// scenarios whose normalized output (stdout, exit code and the resulting state
// files) must stay identical across implementations. The goldens were recorded
// from the original PHP CLI, so the Go binary is held to its exact behaviour.
//
//	go test ./contract                      # check the binary built from this repo
//	TETHER_CONTRACT_IMPL=/abs/tether go test ./contract
//	go test ./contract -update              # re-record goldens (review the diff!)
package contract

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
)

var update = flag.Bool("update", false, "re-record the golden files from the implementation under test")

// step is one CLI call. Args may contain {T1}, {CLI1}, ... placeholders that
// resolve to the real ids seen earlier in the same scenario.
type step struct {
	args    []string
	stdin   string
	updates string   // getUpdates batch the fake Telegram returns next (JSON array)
	env     []string // extra KEY=VALUE for this step ({ROOT} allowed)
}

type scenario struct {
	name     string
	noState  bool // start without a channel file
	telegram bool // talk to a fake Telegram API and record every call
	steps    []step
}

func scenarios() []scenario {
	return []scenario{
		{name: "missing_channel", noState: true, steps: []step{
			{args: []string{"inbox:read", "--json"}},
			{args: []string{"task:list", "--no-notify"}},
		}},
		{name: "unknown_command", steps: []step{
			{args: []string{"nope:nothing"}},
			{args: []string{"inbox:read", "--help"}},
		}},
		{name: "inbox", steps: []step{
			{args: []string{"inbox:read"}},
			{args: []string{"human:message", "hello there"}},
			{args: []string{"inbox:read", "--peek"}},
			{args: []string{"inbox:read", "--json"}},
			{args: []string{"inbox:read", "--json"}},
			{args: []string{"human:message", "second"}},
			{args: []string{"inbox:read"}},
		}},
		{name: "tasks", steps: []step{
			{args: []string{"task:add", "Alpha", "Beta", "--no-notify"}},
			{args: []string{"task:list", "--no-notify"}},
			{args: []string{"task:list", "--no-notify", "--json"}},
			{args: []string{"task:start", "{T1}", "--no-notify"}},
			{args: []string{"task:start", "{T2}", "--no-notify"}},
			{args: []string{"task:complete", "{T1}", "--result=done well", "--no-notify"}},
			{args: []string{"task:set", "{T2}", "analysing", "--no-notify"}},
			{args: []string{"task:list", "--no-notify"}},
		}},
		{name: "state_write", steps: []step{
			{args: []string{"state:write"}, stdin: `{"status":"awaiting_user","agent_reasoning":["one","two"],"questions_for_user":[{"id":"q1","question":"Pick one?","options":["a) x","b) y"],"recommendation":"a","asked_at":"2026-01-01T00:00:00+00:00"}],"next_actions":["do x"]}`},
			{args: []string{"inbox:read", "--all"}},
			{args: []string{"state:write"}, stdin: `{"status":"idle","agent_reasoning":[],"questions_for_user":[],"next_actions":[]}`},
			{args: []string{"inbox:read", "--all"}},
			{args: []string{"state:write"}, stdin: `not json`},
		}},
		{name: "tasks_json_and_gates", steps: []step{
			{args: []string{"task:add", "One", "  ", "Two", "--no-notify", "--json"}},
			{args: []string{"task:list", "--json"}},
			{args: []string{"task:set", "{T1},{T2}", "working"}},
			{args: []string{"task:set", "{T1}", "bogus"}},
			{args: []string{"task:set", "{T1}", "working", "--json"}},
			{args: []string{"task:set", "{T2}", "analysing"}},
			{args: []string{"task:start", "nope", "--json"}},
			{args: []string{"task:start", "{T2}", "--status=paused"}},
			{args: []string{"human:message", "wait"}},
			{args: []string{"task:start", "{T2}"}},
			{args: []string{"task:start", "{T2}", "--force", "--status=analysing", "--json"}},
			{args: []string{"task:complete", "{T1}", "missing-id", "--result=ok"}},
			{args: []string{"task:complete", "nope"}},
			{args: []string{"task:add"}},
		}},
		{name: "task_resolve", steps: []step{
			{args: []string{"task:add", "Needs answers", "--no-notify"}},
			{args: []string{"state:write"}, stdin: `{"questions_for_user":[{"id":"q1","question":"Colour?","recommendation":"blue","task_id":"{T1}"},{"id":"q2","question":"Other?","task_id":"t-00000000"},"plain text question"]}`},
			{args: []string{"task:resolve", "{T1}", `--answers={"q1":"red","q9":"x"}`}},
			{args: []string{"task:resolve", "{T1}", `--answers={"q1":"again"}`}},
			{args: []string{"task:resolve", "{T1}"}},
			{args: []string{"task:resolve", "nope", `--answers={"q1":"x"}`, "--json"}},
			{args: []string{"task:list"}},
			{args: []string{"task:start", "{T1}"}},
		}},
		{name: "poll_cadence_and_close", steps: []step{
			{args: []string{"poll:once", "--no-heartbeat"}},
			{args: []string{"poll:once", "--no-heartbeat"}},
			{args: []string{"poll:once", "--cycle=100", "--pretty"}},
			{args: []string{"task:add", "Queued", "--no-notify"}},
			{args: []string{"poll:once", "--cycle=7"}},
			{args: []string{"state:write"}, stdin: `{"status":"working"}`},
			{args: []string{"poll:once", "--cycle=abc", "--max-cycles=0"}},
			{args: []string{"human:message", "@close"}},
			{args: []string{"inbox:read", "--json"}},
			{args: []string{"poll:once"}},
			{args: []string{"task:complete", "{T1}"}},
			{args: []string{"state:write"}, stdin: `{"status":"idle"}`},
			{args: []string{"poll:once"}},
			{args: []string{"poll:once"}},
		}},
		{name: "telegram", telegram: true, steps: []step{
			{args: []string{"task:add", "Ship it"}},
			{args: []string{"task:start", "{T1}"}},
			{args: []string{"state:write"}, stdin: `{"status":"working","agent_reasoning":["first point","  ",7],"next_actions":["deploy",3],"questions_for_user":[{"id":"q1","question":"Which way?","options":["a) left","b) right"],"recommendation":"a","asked_at":"2026-01-01T00:00:00+00:00"},{"id":"q2","question":"Plain?","recommendation":"yes"},"A bare string question",{"id":"q3","question":"One option only","options":["a) only"]},{"id":"q4","question":"Keyed","options":{"x":"Ex","y":"Why"}}]}`},
			{args: []string{"notify:send", "--message=Hello"}},
			{args: []string{"notify:send", "--message=Hello again"}},
			{args: []string{"notify:send"}},
			{args: []string{"notify:send", "positional", "text", "Tasks:", "already"}},
			{args: []string{"notify:send", "--photo={ROOT}/pic.png", "--message=A small picture"}},
			{args: []string{"notify:send", "--document={ROOT}/pic.png", "--message=" + longCaption()}},
			{args: []string{"notify:send", "--photo={ROOT}/missing.png", "--message=x"}},
			{args: []string{"notify:send", "--message=" + strings.Repeat("0123456789", 500)}},
			{args: []string{"notify:send", "--message=FAILME please"}},
			{args: []string{"notify:send", "--role=supervisor", "--message=From the supervisor"}},
			{args: []string{"task:complete", "{T1}", "--result=shipped"}},
		}},
		{name: "listener", telegram: true, steps: []step{
			{args: []string{"state:write"}, stdin: `{"status":"awaiting_user","questions_for_user":[{"id":"q1","question":"Left or right?","options":["a) left","b) right"],"asked_at":"2026-01-01T00:00:00+00:00"},{"id":"q2","question":"Yes?","options":["yes","no"],"asked_at":"2026-01-01T00:00:00+00:00"},{"id":"q3","question":"Open text"}]}`},
			{args: []string{"notify:send", "--message=Questions for you"}},
			{args: []string{"task:add", "Queued work", "--no-notify"}},
			{args: []string{"system:listen", "--once"}, updates: `[
				{"update_id":500,"message":{"from":{"id":42},"chat":{"id":42,"type":"private"},"text":"hello"}},
				{"update_id":501,"message":{"chat":{"id":99,"type":"private"},"text":"wrong chat"}},
				{"update_id":502,"poll_answer":{"user":{"id":42},"poll_id":"poll-101","option_ids":[1]}},
				{"update_id":503,"poll_answer":{"user":{"id":42},"poll_id":"poll-999","option_ids":[0]}},
				{"update_id":504,"message":{"from":{"id":42},"chat":{"id":42,"type":"private"},"text":"Qq2: a thanks"}},
				{"update_id":505,"message":{"from":{"id":42},"chat":{"id":42,"type":"private"},"caption":"look","photo":[{"file_id":"small"},{"file_id":"big"}]}},
				{"update_id":506,"message":{"from":{"id":42},"chat":{"id":42,"type":"private"},"text":"about that","reply_to_message":{"text":"earlier text"}}},
				{"update_id":507,"message":{"from":{"id":42},"chat":{"id":42,"type":"private"},"reply_to_message":{"photo":[{"file_id":"old"}]}}},
				{"update_id":508,"message":{"from":{"id":42},"chat":{"id":42,"type":"private"},"voice":{"file_id":"v1"}}},
				{"update_id":509,"message":{"from":{"id":42},"chat":{"id":42,"type":"group"},"text":"group message"}},
				{"update_id":510,"message":{"from":{"id":42},"chat":{"id":42,"type":"private"},"text":"@Tasks!"}},
				{"update_id":511,"message":{"from":{"id":42},"chat":{"id":42,"type":"private"},"text":"hello"}},
				{"update_id":512,"message":{"from":{"id":42},"chat":{"id":42,"type":"private"},"document":{"file_id":"doc1","mime_type":"image/png","file_name":"Shot.PNG"}}},
				{"update_id":513,"message":{"from":{"id":7,"first_name":"Eve"},"chat":{"id":7,"type":"private"},"text":"let me in"}}
			]`},
			{args: []string{"system:listen", "--once"}},
			{args: []string{"inbox:read"}},
		}},
		{name: "misc_commands", telegram: true, steps: []step{
			{args: []string{"human:message", "first"}},
			{args: []string{"human:message", "second"}},
			{args: []string{"inbox:mark-read", "{CLI1}"}},
			{args: []string{"inbox:mark-read"}},
			{args: []string{"inbox:mark-read", "ALL"}},
			{args: []string{"task:add", "Keep me", "--no-notify"}},
			{args: []string{"state:write"}, stdin: `{"status":"working","agents":{"coder":{"x":1}}}`},
			{args: []string{"state:reset", "--dry-run", "--keep-tasks"}},
			{args: []string{"state:reset", "--keep-tasks", "--keep-agents"}},
			{args: []string{"state:reset"}},
			{args: []string{"system:relay", "--to=nobody", "--text=x"}},
			{args: []string{"system:relay", "--to=coach", "--text=  "}},
			{args: []string{"system:relay", "--to=coder", "--text=hi", "--json"}},
			{args: []string{"system:relay", "--to=coach", "--text=hi"}, env: []string{"TETHER_COACH_CHANNEL={ROOT}/coach.json"}},
			{args: []string{"system:relay", "--to=coder", "--text=from the coach", "--json"}, env: []string{"TETHER_ROLE=coach", "TETHER_CODER_CHANNEL={ROOT}/state/tether.json"}},
			{args: []string{"system:relay", "--to=coder", "--text=pic", "--image={ROOT}/nope.png"}, env: []string{"TETHER_ROLE=coach"}},
			{args: []string{"system:purge", "--lookback=3", "--max-misses=2"}},
			{args: []string{"system:purge", "--lookback=2", "--quiet"}},
		}},
		{name: "supervisor", telegram: true, steps: []step{
			{args: []string{"sup:status"}},
			{args: []string{"state:write"}, stdin: `{"status":"awaiting_user","questions_for_user":[{"id":"q1","question":"Ship?","options":["a) yes","b) no"],"recommendation":"a","asked_at":"2026-01-01T00:00:00+00:00"},{"id":"q2","question":"Unstamped?"},{"id":"q3","question":"Future?","asked_at":"2999-01-01T00:00:00+00:00"}]}`},
			{args: []string{"sup:status"}},
			{args: []string{"sup:pending"}},
			{args: []string{"sup:pending", "--json"}},
			{args: []string{"sup:answer", "q1", "--select=z"}},
			{args: []string{"sup:answer", "q1"}},
			{args: []string{"sup:answer", "q1", "--select=B", "--text=go ahead"}},
			{args: []string{"sup:answer", "q1", "--text=again"}},
			{args: []string{"inbox:read", "--json"}},
			{args: []string{"human:message", "please wait"}},
			{args: []string{"sup:pending"}},
			{args: []string{"sup:cycle", "--json"}},
			{args: []string{"sup:remind", "--no-notify"}},
			{args: []string{"inbox:mark-read", "all"}},
			{args: []string{"human:message", "@Supervisor please answer"}},
			{args: []string{"sup:pending"}},
			{args: []string{"sup:answer", "q2", "--text=done", "--no-notify"}},
			{args: []string{"sup:answer", "q3", "--text=done too", "--no-notify"}},
			{args: []string{"sup:remind", "--no-notify", "--text=Re-read please"}},
			{args: []string{"sup:remind", "--no-notify"}},
			{args: []string{"sup:remind", "--force", "--no-notify"}},
			{args: []string{"sup:rules-check"}},
			{args: []string{"sup:rules-check", "--peek"}},
			{args: []string{"task:add", "Work", "--no-notify"}},
			{args: []string{"task:start", "{T1}", "--force", "--no-notify"}},
			{args: []string{"sup:report", "--no-notify"}},
			{args: []string{"sup:report", "--no-notify"}},
			{args: []string{"sup:report", "--force"}},
			{args: []string{"sup:self-remind"}},
			{args: []string{"sup:self-remind"}},
			{args: []string{"sup:coder-self-remind", "--force"}},
			{args: []string{"sup:coder-self-remind"}},
			{args: []string{"sup:cycle"}},
		}},
		{name: "auto_respond", steps: []step{
			{args: []string{"system:auto-respond", "--once"}},
			{args: []string{"state:write"}, stdin: `{"status":"awaiting_user","questions_for_user":[{"id":"q1","question":"Ship?","options":["a) yes","b) no"],"recommendation":"a"},{"id":"q2","question":"No rec?"},{"id":"q3","question":"Done","answered_by":"supervisor"}]}`},
			{args: []string{"human:message", "hold on"}},
			{args: []string{"system:auto-respond", "--once"}},
			{args: []string{"inbox:mark-read", "all"}},
			{args: []string{"system:auto-respond", "--once", "--interval=5"}},
		}},
		{name: "poll", steps: []step{
			{args: []string{"poll:once", "--no-heartbeat"}},
			{args: []string{"human:message", "ping"}},
			{args: []string{"poll:once", "--no-heartbeat"}},
		}},
	}
}

// longCaption is over the 1024-char photo caption limit, with line breaks,
// so the split-and-follow-up path runs.
func longCaption() string {
	var b strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&b, "Line %02d of a long caption that keeps going for a while.\n", i)
	}
	return b.String()
}

func TestContract(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the goldens use POSIX paths and a sh stop stub; run on macOS or Linux")
	}
	impl := implementation(t)
	for _, sc := range scenarios() {
		t.Run(sc.name, func(t *testing.T) {
			got := run(t, impl, sc)
			golden := filepath.Join("testdata", sc.name+".golden")
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("missing golden %s (run with -update): %v", golden, err)
			}
			if got != string(want) {
				t.Errorf("output differs from %s\n--- want\n%s\n--- got\n%s", golden, want, got)
			}
		})
	}
}

// implementation returns the command to run: TETHER_CONTRACT_IMPL, else the
// tether binary built from this repo (once per test run).
func implementation(t *testing.T) []string {
	if v := strings.TrimSpace(os.Getenv("TETHER_CONTRACT_IMPL")); v != "" {
		return strings.Fields(v)
	}
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "tether-contract-")
		if err != nil {
			buildErr = err
			return
		}
		builtBinary = filepath.Join(dir, "tether")
		if runtime.GOOS == "windows" {
			builtBinary += ".exe"
		}
		out, err := exec.Command("go", "build", "-o", builtBinary, "../cmd/tether").CombinedOutput()
		if err != nil {
			buildErr = fmt.Errorf("go build: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return []string{builtBinary}
}

var (
	buildOnce   sync.Once
	builtBinary string
	buildErr    error
)

func run(t *testing.T, impl []string, sc scenario) string {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if !sc.noState {
		if err := os.WriteFile(filepath.Join(state, "tether.json"), []byte(initialChannel), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// @close stops the daemons; a stub keeps the test from touching real ones.
	stop := filepath.Join(root, "stop.sh")
	if err := os.WriteFile(stop, []byte("#!/bin/sh\necho stub stop\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "pic.png"), []byte("not really a png"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := isolatedEnv(root, state)
	var api *fakeTelegram
	if sc.telegram {
		api = newFakeTelegram()
		defer api.Close()
		env = withTelegram(env, api.URL)
	}

	n := newNormalizer(root)
	var out strings.Builder
	for _, st := range sc.steps {
		args := make([]string, len(st.args))
		for i, a := range st.args {
			args[i] = n.resolve(a)
		}
		if st.updates != "" && api != nil {
			api.queue(st.updates)
		}
		cmd := exec.Command(impl[0], append(impl[1:], args...)...)
		cmd.Dir = root
		cmd.Env = env
		for _, kv := range st.env {
			cmd.Env = append(cmd.Env, n.resolve(kv))
		}
		cmd.Stdin = strings.NewReader(n.resolve(st.stdin))
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		code := 0
		if err := cmd.Run(); err != nil {
			exitErr, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatalf("run %v: %v", args, err)
			}
			code = exitErr.ExitCode()
		}

		fmt.Fprintf(&out, "$ tether %s\n", strings.Join(st.args, " "))
		fmt.Fprintf(&out, "exit=%d\n", code)
		if s := n.text(stdout.String()); s != "" {
			fmt.Fprintf(&out, "--- stdout\n%s\n", s)
		}
		if s := n.text(stderr.String()); s != "" {
			fmt.Fprintf(&out, "--- stderr\n%s\n", s)
		}
		if api != nil {
			if calls := api.take(); len(calls) > 0 {
				fmt.Fprintf(&out, "--- telegram\n%s\n", n.text(strings.Join(calls, "\n")))
			}
		}
		for _, f := range []string{"tether.json", "runtime/finished_tasks.json", "logs/listen.log", "runtime/checklist_state.json", "runtime/poll_state.json", "runtime/telegram_offset.txt"} {
			if raw, err := os.ReadFile(filepath.Join(state, f)); err == nil {
				fmt.Fprintf(&out, "--- %s\n%s\n", f, n.text(string(raw)))
			}
		}
		out.WriteString("\n")
	}
	return out.String()
}

func isolatedEnv(root, state string) []string {
	env := []string{
		"TETHER_ROOT=" + root,
		"TETHER_DIR=" + state,
		"TETHER_NO_TELEGRAM=1",
		// The recorded flows use native polls: answer buttons carry random
		// tokens, so they are covered by unit tests instead.
		"TETHER_BUTTONS=0",
		"TETHER_STOP_SCRIPT=" + filepath.Join(root, "stop.sh"),
		// The binary is built into a temp dir; its code folder (docs, inbox
		// paths) is this repo, as in a real install.
		"TETHER_CODE_DIR=" + repoRoot(),
	}
	for _, kv := range os.Environ() {
		key := strings.SplitN(kv, "=", 2)[0]
		if key == "PATH" || key == "HOME" || key == "SYSTEMROOT" || key == "TMPDIR" || key == "TEMP" || key == "TMP" {
			env = append(env, kv)
		}
	}
	return env
}

const initialChannel = `{
    "status": "idle",
    "agent_reasoning": [],
    "questions_for_user": [],
    "next_actions": [],
    "dry_run": {
        "required": false,
        "commands": [],
        "impact": ""
    },
    "user_communications": [],
    "tasks": [],
    "agents": {
        "supervisor": {},
        "coder": {}
    }
}
`

// normalizer replaces run-specific values (ids, timestamps, temp paths) with
// stable tokens, and canonicalizes JSON so formatting and key order do not
// matter, only content.
type normalizer struct {
	root  string
	ids   map[string]string // real id -> token
	back  map[string]string // token -> real id
	count map[string]int
}

var (
	reTask  = regexp.MustCompile(`\bt-[0-9a-f]{8}\b`)
	reCLI   = regexp.MustCompile(`\bcli-\d{14}-[0-9a-f]{6}\b`)
	reRelay = regexp.MustCompile(`\brelay-\d{14}-\d{4}\b`)
	// Elapsed time and supervisor message ids depend on the clock.
	reElapsed  = regexp.MustCompile(`\b\d+m \d+s\b`)
	reThrottle = regexp.MustCompile(`throttled: \d+s`)
	reClock    = regexp.MustCompile(`\[\d{2}:\d{2}:\d{2}\]`)
	// The report fingerprint hashes the (random) task id.
	reFingerprint = regexp.MustCompile(`"last_report_fingerprint": "[0-9a-f]{40}"`)
	reSupID       = regexp.MustCompile(`\bsup-(?:rem-)?[0-9a-f]{8,10}\b`)
	reISO         = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})`)
	reStamp       = regexp.MustCompile(`\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}`)
	rePlace       = regexp.MustCompile(`\{(T|CLI)\d+\}|\{ROOT\}`)
	// How the CLI names itself (php /x/tether, tether/tether, ...) is not part
	// of the contract; where its docs live is not either.
	reCmd  = regexp.MustCompile("(?:php )?(?:[^\\s`'\"]*/)?tether( (?:list|[a-z]+:[a-z-]+))")
	reDocs = regexp.MustCompile(`[^\s"']*/docs/(boot\.[a-z]+\.md)`)
)

func newNormalizer(root string) *normalizer {
	return &normalizer{root: root, ids: map[string]string{}, back: map[string]string{}, count: map[string]int{}}
}

func (n *normalizer) token(prefix, real string) string {
	if tok, ok := n.ids[real]; ok {
		return tok
	}
	n.count[prefix]++
	tok := fmt.Sprintf("{%s%d}", prefix, n.count[prefix])
	n.ids[real], n.back[tok] = tok, real
	return tok
}

func (n *normalizer) resolve(arg string) string {
	return rePlace.ReplaceAllStringFunc(arg, func(tok string) string {
		if tok == "{ROOT}" {
			return n.root
		}
		if real, ok := n.back[tok]; ok {
			return real
		}
		return tok
	})
}

func (n *normalizer) text(s string) string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return ""
	}
	if canon, ok := canonicalJSON(s); ok {
		s = canon
	}
	for _, root := range []string{n.root, evalSymlinks(n.root)} {
		s = strings.ReplaceAll(s, root, "<ROOT>")
	}
	code := repoRoot()
	for _, dir := range []string{code, evalSymlinks(code)} {
		s = strings.ReplaceAll(s, dir, "<CODE>")
	}
	s = reCmd.ReplaceAllString(s, "<CLI>$1")
	s = reDocs.ReplaceAllString(s, "<DOCS>/$1")
	s = reTask.ReplaceAllStringFunc(s, func(id string) string { return n.token("T", id) })
	s = reCLI.ReplaceAllStringFunc(s, func(id string) string { return n.token("CLI", id) })
	s = reRelay.ReplaceAllStringFunc(s, func(id string) string { return n.token("RELAY", id) })
	s = reElapsed.ReplaceAllString(s, "<ELAPSED>")
	s = reThrottle.ReplaceAllString(s, "throttled: <N>s")
	s = reFingerprint.ReplaceAllString(s, `"last_report_fingerprint": "<FP>"`)
	s = reSupID.ReplaceAllStringFunc(s, func(id string) string { return n.token("SUP", id) })
	s = reISO.ReplaceAllString(s, "<TS>")
	s = reClock.ReplaceAllString(s, "[<CLOCK>]")
	s = reStamp.ReplaceAllString(s, "<TS>")
	return s
}

// repoRoot is this repository's root folder.
func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Dir(filepath.Dir(file))
}

func evalSymlinks(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}

// canonicalJSON re-encodes a JSON document with sorted keys and fixed
// indentation; ok is false when s is not a single JSON value.
func canonicalJSON(s string) (string, bool) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return "", false
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil || dec.More() {
		return "", false
	}
	var buf bytes.Buffer
	writeCanonical(&buf, v, "")
	return buf.String(), true
}

func writeCanonical(buf *bytes.Buffer, v any, indent string) {
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			// PHP decodes {} to an empty array and writes it back as [], so an
			// empty object and an empty list count as the same thing.
			buf.WriteString("[]")
			return
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteString("{\n")
		for i, k := range keys {
			kb, _ := json.Marshal(k)
			buf.WriteString(indent + "  " + string(kb) + ": ")
			writeCanonical(buf, x[k], indent+"  ")
			if i < len(keys)-1 {
				buf.WriteString(",")
			}
			buf.WriteString("\n")
		}
		buf.WriteString(indent + "}")
	case []any:
		if len(x) == 0 {
			buf.WriteString("[]")
			return
		}
		buf.WriteString("[\n")
		for i, e := range x {
			buf.WriteString(indent + "  ")
			writeCanonical(buf, e, indent+"  ")
			if i < len(x)-1 {
				buf.WriteString(",")
			}
			buf.WriteString("\n")
		}
		buf.WriteString(indent + "]")
	default:
		enc := json.NewEncoder(buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(x)
		buf.Truncate(buf.Len() - 1) // drop Encode's newline
	}
}
