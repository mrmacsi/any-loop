package autostart

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func entry(t *testing.T, goos string) Entry {
	home := t.TempDir()
	return Entry{
		GOOS: goos,
		Exe:  "/work/my app/tether/tether",
		Root: "/work/my app",
		Log:  "/work/my app/tether/logs/autostart.log",
		Home: home,
		Path: "/usr/bin:/bin",
		Run:  func(string, ...string) (string, error) { return "", nil },
	}
}

func TestIDIsStableAndPerProject(t *testing.T) {
	a := entry(t, "darwin")
	b := a
	b.Root = "/work/other"
	if a.ID() != entry(t, "linux").ID() {
		t.Error("ID depends on more than the project folder")
	}
	if a.ID() == b.ID() {
		t.Error("two projects share an ID")
	}
	if !strings.HasPrefix(a.ID(), "tether-my-app-") {
		t.Errorf("ID = %q", a.ID())
	}
}

func TestMacEnableDisable(t *testing.T) {
	e := entry(t, "darwin")
	if e.Enabled() {
		t.Fatal("enabled before Enable")
	}
	if err := e.Enable(); err != nil {
		t.Fatal(err)
	}
	if !e.Enabled() {
		t.Fatal("not enabled after Enable")
	}
	b, _ := os.ReadFile(e.File())
	for _, want := range []string{"<string>/work/my app/tether/tether</string>", "<string>system:start</string>", "<key>RunAtLoad</key>", "<key>AbandonProcessGroup</key>"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("plist misses %q", want)
		}
	}
	if !strings.HasPrefix(e.File(), filepath.Join(e.Home, "Library", "LaunchAgents")) {
		t.Errorf("plist at %s", e.File())
	}
	if err := e.Disable(); err != nil || e.Enabled() {
		t.Fatalf("Disable: err=%v enabled=%v", err, e.Enabled())
	}
	if err := e.Disable(); err != nil {
		t.Errorf("second Disable: %v", err)
	}
}

func TestPlistIsValidXML(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("plutil is macOS only")
	}
	e := entry(t, "darwin")
	e.Root = "/work/a&b <c>"
	if err := e.Enable(); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("plutil", "-lint", e.File()).CombinedOutput(); err != nil {
		t.Fatalf("plutil: %v %s", err, out)
	}
}

func TestLinuxDesktopEntry(t *testing.T) {
	e := entry(t, "linux")
	if err := e.Enable(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(e.File())
	s := string(b)
	if !strings.Contains(s, "[Desktop Entry]") || !strings.Contains(s, "system:start") {
		t.Errorf("desktop entry = %q", s)
	}
	if !strings.HasSuffix(e.File(), filepath.Join(".config", "autostart", e.ID()+".desktop")) {
		t.Errorf("file = %s", e.File())
	}
	// The Exec line must survive a space in the project path.
	if runtime.GOOS != "windows" {
		line := ""
		for _, l := range strings.Split(s, "\n") {
			if strings.HasPrefix(l, "Exec=") {
				line = strings.TrimPrefix(l, "Exec=")
			}
		}
		script := strings.TrimPrefix(line, "sh -c ")
		out, err := exec.Command("sh", "-c", "printf '%s' "+script).Output()
		if err != nil || !strings.Contains(string(out), "cd '/work/my app'") {
			t.Errorf("Exec quoting broken: %q (%v)", out, err)
		}
	}
}

type fakeRunKey map[string]string

func (f fakeRunKey) Get(n string) (string, bool) { v, ok := f[n]; return v, ok }
func (f fakeRunKey) Set(n, v string) error       { f[n] = v; return nil }
func (f fakeRunKey) Delete(n string) error       { delete(f, n); return nil }

func TestWindowsUsesRunKey(t *testing.T) {
	e := entry(t, "windows")
	reg := fakeRunKey{}
	e.Reg = reg
	e.Run = func(name string, args ...string) (string, error) {
		t.Errorf("no programs may be started on Windows: %s %v", name, args)
		return "", nil
	}
	if err := e.Enable(); err != nil || !e.Enabled() {
		t.Fatalf("Enable: %v", err)
	}
	if v := reg[e.ID()]; v != `"/work/my app/tether/tether" system:start` {
		t.Errorf("Run value = %q", v)
	}
	if err := e.Disable(); err != nil || e.Enabled() {
		t.Fatalf("Disable: %v", err)
	}
	if len(reg) != 0 {
		t.Errorf("left %v", reg)
	}
}
