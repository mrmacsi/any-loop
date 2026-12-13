package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mrmacsi/any-loop/internal/listener"
	"github.com/mrmacsi/any-loop/internal/waiter"
)

func TestHookStopBlocksWhenNothingWaits(t *testing.T) {
	a := testApp(t)
	file := waiter.File(a.Layout.RuntimeDir(), a.Store.Path)
	cmd := HookStop{a}

	// No loop ever ran here: stop freely.
	if _, out, _ := run(cmd, `{}`); out != "" {
		t.Fatalf("no marker: %q", out)
	}

	// A wait ended (a message came in) and nothing waits now: block.
	done := waiter.Start(file)
	if _, out, _ := run(cmd, `{}`); out != "" {
		t.Fatalf("while waiting: %q", out)
	}
	done(0)
	_, out, _ := run(cmd, `{"stop_hook_active":false}`)
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil || got["decision"] != "block" || !strings.Contains(got["reason"], "poll:run") {
		t.Fatalf("ended wait: %q", out)
	}

	// Already sent back once: let it stop.
	if _, out, _ := run(cmd, `{"stop_hook_active":true}`); out != "" {
		t.Fatalf("second stop: %q", out)
	}

	// system:stop after the wait closes the loop.
	time.Sleep(10 * time.Millisecond)
	listener.MarkStopped(a.Layout.RuntimeDir(), "coder")
	future := time.Now().Add(2 * time.Second)
	os.Chtimes(listener.StopFileFor(a.Layout.RuntimeDir(), "coder"), future, future)
	if _, out, _ := run(cmd, `{}`); out != "" {
		t.Fatalf("after system:stop: %q", out)
	}
}

func TestHookStopAllowsAfterClose(t *testing.T) {
	a := testApp(t)
	waiter.Start(waiter.File(a.Layout.RuntimeDir(), a.Store.Path))(waiter.CloseCode)
	if _, out, _ := run(HookStop{a}, `{}`); out != "" {
		t.Fatalf("after @close: %q", out)
	}
}

func TestHookInstallKeepsOtherSettings(t *testing.T) {
	a := testApp(t)
	file := hookSettingsFile(a)
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte(`{"permissions":{"allow":["Bash(ls)"]},"hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"}]}],"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"x"}]}]}}`), 0o644)

	if code, out, _ := run(HookInstall{a}, "", "on"); code != 0 || !strings.Contains(out, "Stop hook: on") {
		t.Fatalf("on: %d %q", code, out)
	}
	if _, out, _ := run(HookInstall{a}, "", "on"); !strings.Contains(out, "already on") {
		t.Fatalf("second on: %q", out)
	}
	raw, _ := os.ReadFile(file)
	s := string(raw)
	for _, want := range []string{`"Bash(ls)"`, `"say done"`, `"PreToolUse"`, `hook:stop`} {
		if !strings.Contains(s, want) {
			t.Fatalf("settings lost %s:\n%s", want, s)
		}
	}
	if strings.Count(s, "hook:stop") != 1 {
		t.Fatalf("hook added twice:\n%s", s)
	}
	if _, out, _ := run(HookInstall{a}, "", "status"); !strings.Contains(out, "Stop hook: on") {
		t.Fatalf("status: %q", out)
	}

	run(HookInstall{a}, "", "off")
	raw, _ = os.ReadFile(file)
	s = string(raw)
	if strings.Contains(s, "hook:stop") || !strings.Contains(s, `"say done"`) || !strings.Contains(s, `"PreToolUse"`) {
		t.Fatalf("off:\n%s", s)
	}
}

func TestHookInstallRefusesBrokenSettings(t *testing.T) {
	a := testApp(t)
	file := hookSettingsFile(a)
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte(`{broken`), 0o644)
	if code, _, _ := run(HookInstall{a}, "", "on"); code == 0 {
		t.Fatal("broken settings should fail, not be overwritten")
	}
	raw, _ := os.ReadFile(file)
	if string(raw) != `{broken` {
		t.Fatalf("file changed: %q", raw)
	}
}
