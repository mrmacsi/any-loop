package commands

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTetherOnlyEnv(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]bool{
		"# c\nTELEGRAM_BOT_TOKEN=x\nTETHER_MACHINE=mac\n\n": true,
		"export TELEGRAM_CHAT_ID=1\n":                       true,
		"TELEGRAM_BOT_TOKEN=x\nDB_PASSWORD=y\n":             false,
	}
	for body, want := range cases {
		p := filepath.Join(dir, ".env")
		os.WriteFile(p, []byte(body), 0o600)
		if got := tetherOnlyEnv(p); got != want {
			t.Errorf("%q: %v, want %v", body, got, want)
		}
	}
	if tetherOnlyEnv(filepath.Join(dir, "missing")) {
		t.Error("missing file counted as tether-only")
	}
}

func TestRemoveIfEmptySettings(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".claude")
	os.MkdirAll(dir, 0o755)
	file := filepath.Join(dir, "settings.local.json")
	setStopHook(file, `"/x/tether" hook:stop`, true)
	setStopHook(file, `"/x/tether" hook:stop`, false)
	removeIfEmptySettings(file)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("empty settings and folder should be gone")
	}

	os.MkdirAll(dir, 0o755)
	os.WriteFile(file, []byte(`{"permissions":{}}`), 0o644)
	removeIfEmptySettings(file)
	if _, err := os.Stat(file); err != nil {
		t.Fatal("settings with content must stay")
	}
}

func TestUninstallCancelsWithoutYes(t *testing.T) {
	a := testApp(t)
	code, out, _ := run(SystemUninstall{a}, "no\n")
	if code == 0 || !contains([]string{out}, out) {
		t.Fatalf("code %d", code)
	}
	if _, err := os.Stat(a.Layout.CodeDir); err != nil {
		t.Fatal("cancel must not delete anything")
	}
}
