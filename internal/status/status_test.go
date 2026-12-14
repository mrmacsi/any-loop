package status

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParsePmset(t *testing.T) {
	cases := map[string]string{
		"Now drawing from 'AC Power'\n -InternalBattery-0 (id=1)\t100%; charged; 0:00 remaining present: true": "100%, charged",
		" -InternalBattery-0 (id=1)\t57%; discharging; 3:12 remaining present: true":                           "57%, discharging",
		" -InternalBattery-0 (id=1)\t80%; AC attached; not charging present: true":                             "80%, on power",
		"Now drawing from 'AC Power'": "no battery (mains power)",
	}
	for in, want := range cases {
		if got := ParsePmset(in).String(); got != want {
			t.Errorf("ParsePmset(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWindowsPowerStatus(t *testing.T) {
	cases := []struct {
		ac, flag, pct byte
		want          string
	}{
		{0, 0, 80, "80%, discharging"},
		{1, 8, 50, "50%, charging"},
		{1, 0, 100, "100%, charged"},
		{1, 0, 90, "90%, on power"},
		{1, 128, 255, "no battery (mains power)"},
		{255, 255, 255, "no battery (mains power)"},
	}
	for _, c := range cases {
		if got := WindowsPowerStatus(c.ac, c.flag, c.pct).String(); got != c.want {
			t.Errorf("WindowsPowerStatus(%d,%d,%d) = %q, want %q", c.ac, c.flag, c.pct, got, c.want)
		}
	}
}

func TestParseLinuxBattery(t *testing.T) {
	if got := ParseLinuxBattery("64\n", "Charging\n").String(); got != "64%, charging" {
		t.Errorf("got %q", got)
	}
	if ParseLinuxBattery("", "").OK {
		t.Error("empty capacity read as a battery")
	}
}

func TestDuration(t *testing.T) {
	cases := map[time.Duration]string{
		12 * time.Second:              "12s",
		5 * time.Minute:               "5m",
		2*time.Hour + 3*time.Minute:   "2h 3m",
		50*time.Hour + 10*time.Minute: "2d 2h",
		-time.Second:                  "0s",
	}
	for d, want := range cases {
		if got := Duration(d); got != want {
			t.Errorf("Duration(%s) = %q, want %q", d, got, want)
		}
	}
	if Ago(time.Now(), time.Time{}) != "never" {
		t.Error("zero time is not never")
	}
}

func TestSizeAndDisk(t *testing.T) {
	if Size(5<<30) != "5 GB" || Size(300<<20) != "300 MB" {
		t.Errorf("Size: %s %s", Size(5<<30), Size(300<<20))
	}
	d := ReadDisk(t.TempDir())
	if !d.OK || d.Total == 0 || d.Free > d.Total {
		t.Errorf("ReadDisk = %+v", d)
	}
}

func TestReadGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	if g := ReadGit(dir); g.OK || g.String() != "not a git repository" {
		t.Errorf("plain folder: %+v", g)
	}
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644)
	git("add", "a.txt")
	git("commit", "-qm", "first commit")
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("b"), 0o644)
	g := ReadGit(dir)
	if !g.OK || g.Branch != "main" || g.Changed != 1 || g.LastSubj != "first commit" {
		t.Fatalf("ReadGit = %+v", g)
	}
	if s := g.String(); !strings.HasPrefix(s, "main, 1 changed file; last commit ") || !strings.HasSuffix(s, `"first commit"`) {
		t.Errorf("String = %q", s)
	}
}
