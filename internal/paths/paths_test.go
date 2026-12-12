package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func noEnv(string) (string, bool) { return "", false }

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return realpath(p)
}

func touch(t *testing.T, p string) {
	t.Helper()
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRootDetection(t *testing.T) {
	base := t.TempDir()

	legacy := mkdir(t, base, "legacy", ".tether")
	named := mkdir(t, base, "named", "tether")
	renamed := mkdir(t, base, "renamed", "agent-bridge")
	touch(t, filepath.Join(base, "renamed", ".env"))
	standalone := mkdir(t, base, "standalone", "any-loop")
	touch(t, filepath.Join(standalone, ".env"))

	cases := []struct {
		name, code, want string
	}{
		{"legacy .tether -> parent", legacy, filepath.Dir(legacy)},
		{"visible tether/, no .env yet -> parent", named, filepath.Dir(named)},
		{"any name, .env in parent -> parent", renamed, filepath.Dir(renamed)},
		{".env in code folder -> standalone", standalone, standalone},
	}
	for _, c := range cases {
		if got := Detect(c.code, noEnv).Root; got != c.want {
			t.Errorf("%s: root = %s, want %s", c.name, got, c.want)
		}
	}

	override := mkdir(t, base, "elsewhere")
	got := Detect(named, func(k string) (string, bool) {
		if k == "TETHER_ROOT" {
			return override, true
		}
		return "", false
	}).Root
	if got != override {
		t.Errorf("TETHER_ROOT should win, got %s", got)
	}
}

func TestRelativePathsFollowFolderName(t *testing.T) {
	l := Layout{CodeDir: "/p/agent-bridge", StateDir: "/p/agent-bridge", Root: "/p"}
	if got := l.CLI(); got != "php agent-bridge/tether" {
		t.Errorf("CLI = %q", got)
	}
	if got := l.Path("docs/boot.coder.md"); got != "agent-bridge/docs/boot.coder.md" {
		t.Errorf("Path = %q", got)
	}

	standalone := Layout{CodeDir: "/p", StateDir: "/p", Root: "/p"}
	if got := standalone.CLI(); got != "php tether" {
		t.Errorf("standalone CLI = %q", got)
	}
	if got := standalone.Path(""); got != "." {
		t.Errorf("standalone Path() = %q", got)
	}

	outside := Layout{CodeDir: "/opt/tether", StateDir: "/opt/tether", Root: "/work"}
	if got := outside.RelDir(); got != "/opt/tether" {
		t.Errorf("outside RelDir = %q", got)
	}
}

func TestResolveAndFiles(t *testing.T) {
	l := Layout{CodeDir: "/p/tether", StateDir: "/p/tether", Root: "/p"}
	for in, want := range map[string]string{
		"rel/x.json":  "/p/rel/x.json",
		"/abs/x.json": "/abs/x.json",
		`C:\x\y.json`: `C:\x\y.json`,
		`\\srv\share`: `\\srv\share`,
	} {
		if got := l.Resolve(in); got != want {
			t.Errorf("Resolve(%q) = %q, want %q", in, got, want)
		}
	}

	custom := func(k string) (string, bool) {
		switch k {
		case "TETHER_CHANNEL_FILE":
			return "tether/coach_channel.json", true
		case "TETHER_OFFSET_FILE":
			return "/tmp/off.txt", true
		}
		return "", false
	}
	if got := l.Channel(noEnv); got != filepath.Join("/p/tether", "tether.json") {
		t.Errorf("default channel = %q", got)
	}
	if got := l.Channel(custom); got != "/p/tether/coach_channel.json" {
		t.Errorf("custom channel = %q", got)
	}
	if got := l.OffsetFile(custom); got != "/tmp/off.txt" {
		t.Errorf("custom offset = %q", got)
	}
	if got := l.OffsetFile(noEnv); got != filepath.Join("/p/tether", "runtime", "telegram_offset.txt") {
		t.Errorf("default offset = %q", got)
	}
}
