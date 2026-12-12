package logx

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLogAppendsAndEchoes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	var echo bytes.Buffer
	at := time.Date(2026, 12, 12, 1, 2, 3, 0, time.UTC)
	l := Logger{Dir: dir, Echo: &echo, Now: func() time.Time { return at }}

	if err := l.Log("first"); err != nil {
		t.Fatal(err)
	}
	l.Echo = nil
	l.Log("second")

	raw, _ := os.ReadFile(filepath.Join(dir, "listen.log"))
	want := "[2026-12-12 01:02:03] first\n[2026-12-12 01:02:03] second\n"
	if string(raw) != want {
		t.Errorf("log = %q", raw)
	}
	if echo.String() != "[2026-12-12 01:02:03] first\n" {
		t.Errorf("echo = %q", echo.String())
	}
}
