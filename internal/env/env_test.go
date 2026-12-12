package env

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDotenvParsing(t *testing.T) {
	file := write(t, "# comment\n\nA=1\nB = \"quoted value\"\nC='single'\nNOEQUALS\nA=second\nEMPTY=\nD=has=equals\n")
	e := NewWithLookup(file, func(string) (string, bool) { return "", false })

	cases := map[string]string{"A": "1", "B": "quoted value", "C": "single", "D": "has=equals"}
	for k, want := range cases {
		if got, _ := e.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if _, ok := e.Get("EMPTY"); ok {
		t.Error("empty value should count as unset")
	}
	if _, ok := e.Get("NOEQUALS"); ok {
		t.Error("line without = should be skipped")
	}
}

func TestProcessEnvWins(t *testing.T) {
	file := write(t, "TOKEN=from-file\nOTHER=file\n")
	proc := map[string]string{"TOKEN": "from-process", "OTHER": ""}
	e := NewWithLookup(file, func(k string) (string, bool) { v, ok := proc[k]; return v, ok })

	if got, _ := e.Get("TOKEN"); got != "from-process" {
		t.Errorf("TOKEN = %q, want process value", got)
	}
	if got, _ := e.Get("OTHER"); got != "file" {
		t.Errorf("empty process value should fall back to .env, got %q", got)
	}
}

func TestTypedGetters(t *testing.T) {
	proc := map[string]string{"N": "120", "SMALL": "5", "BAD": "12x", "YES": "yes", "NO": "0"}
	e := NewWithLookup("", func(k string) (string, bool) { v, ok := proc[k]; return v, ok })

	if got := e.Int("N", 3600, 60); got != 120 {
		t.Errorf("Int N = %d", got)
	}
	if got := e.Int("SMALL", 3600, 60); got != 60 {
		t.Errorf("Int clamps to min, got %d", got)
	}
	if got := e.Int("BAD", 3600, 60); got != 3600 {
		t.Errorf("Int non-digits uses default, got %d", got)
	}
	if got := e.Int("MISSING", 30, 0); got != 30 {
		t.Errorf("Int missing uses default, got %d", got)
	}
	if !e.Bool("YES") || e.Bool("NO") || e.Bool("MISSING") {
		t.Error("Bool mismatch")
	}
	if got := e.String("MISSING", "dflt"); got != "dflt" {
		t.Errorf("String default = %q", got)
	}
}
