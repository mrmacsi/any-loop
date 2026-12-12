package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Windows installs ship tether.exe only; preflight must accept it.
func TestPreflightFindsWindowsBinary(t *testing.T) {
	for _, name := range []string{"tether", "tether.exe"} {
		t.Run(name, func(t *testing.T) {
			a := testApp(t)
			if err := os.WriteFile(filepath.Join(a.Layout.CodeDir, name), []byte("bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			_, out, _ := run(SystemPreflight{a}, "")
			if !strings.Contains(out, "(found)") || strings.Contains(out, "not found") {
				t.Errorf("binary %s not accepted:\n%s", name, out)
			}
		})
	}
}

func TestPreflightReportsMissingBinary(t *testing.T) {
	a := testApp(t)
	_, out, _ := run(SystemPreflight{a}, "")
	if !strings.Contains(out, "(missing)") || !strings.Contains(out, "not found") {
		t.Errorf("missing binary not reported:\n%s", out)
	}
}
