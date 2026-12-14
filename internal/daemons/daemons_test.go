package daemons

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

var rows = []string{
	"  101 /usr/bin/php /p/tether/tether system:listen",
	"  102 php /p/tether/tether system:listen --role=coach",
	"  103 php tether/tether system:auto-respond --interval=20",
	"  104 php tether/tether poll:run",
	"  105 /p/tether/bin/tether-go system:listen",
	"  111 /p/tether/tether system:listen",
	"  106 vim notes-about-tether-system:listen.txt",
	"  107 php /other/tether/tether system:listen",
	"  108 /bin/zsh -c cd /x && php /p/tether/tether system:listen; echo done",
	`  109 "C:\php\php.exe" "C:\p\tether\tether" system:listen`,
	`  110 "C:\p\tether\bin\tether-go.exe" system:listen --role=coach`,
	"  112 /p/tether/tether awake:run interval=1m",
	"  113 /other/tether/tether awake:run",
	"  114 /bin/zsh -c /p/tether/tether awake:run",
	`  115 "C:\p\tether\tether.exe" system:listen`,
	`  116 C:\p\tether\tether.exe awake:run interval=1m`,
	"garbage",
}

func fake(os string, calls *[]string) Daemons {
	d := Daemons{
		CodeDir: map[string]string{"windows": `c:\P\tether`}[os] + map[bool]string{true: "", false: "/p/tether"}[os == "windows"],
		OS:      os,
		Self:    -1,
		Run: func(cmd string) (int, []string) {
			*calls = append(*calls, cmd)
			if strings.HasPrefix(cmd, "ps ") {
				return 0, rows
			}
			return 0, nil
		},
	}
	if os == "windows" {
		d.List = func() map[int]string {
			*calls = append(*calls, "list")
			return ParseProcessLines(rows)
		}
		d.Kill = func(pid int) bool {
			*calls = append(*calls, "kill "+strconv.Itoa(pid))
			return true
		}
	}
	return d
}

func keys(m map[int]string) []int {
	var out []int
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

func TestMatchingIsScopedToThisInstall(t *testing.T) {
	var calls []string
	d := fake("darwin", &calls)
	if got := keys(d.HostDaemons()); !reflect.DeepEqual(got, []int{101, 102, 103, 105, 111}) {
		t.Errorf("daemons = %v (poll:run, other projects and shells must not match)", got)
	}
	if got := keys(d.MainListeners()); !reflect.DeepEqual(got, []int{101, 105, 111}) {
		t.Errorf("main = %v", got)
	}
	if got := keys(d.CoachListeners()); !reflect.DeepEqual(got, []int{102}) {
		t.Errorf("coach = %v", got)
	}
}

func TestWindowsMatchingAndStop(t *testing.T) {
	var calls []string
	d := fake("windows", &calls)
	if got := keys(d.HostDaemons()); !reflect.DeepEqual(got, []int{103, 109, 110, 115}) {
		t.Errorf("windows daemons = %v", got)
	}
	if calls[0] != "list" {
		t.Errorf("process scan = %q (native, no PowerShell)", calls[0])
	}
	calls = nil
	if got := d.Stop(true); !reflect.DeepEqual(got, []int{110}) || len(calls) != 2 || calls[1] != "kill 110" {
		t.Errorf("coach stop = %v calls %q", got, calls)
	}
}

func TestContainer(t *testing.T) {
	var calls []string
	d := Daemons{Container: "app", OS: "linux", Run: func(cmd string) (int, []string) {
		calls = append(calls, cmd)
		return 0, []string{"other", "app"}
	}}
	if !d.ContainerRunning() {
		t.Error("container should be running")
	}
	d.SpawnInContainer("php tether/tether", []string{"system:listen", "--role=coach"}, map[string]string{"B": "2", "A": "1"})
	if last := calls[len(calls)-1]; last != `docker exec -d 'app' env 'A=1' 'B=2' php tether/tether 'system:listen' '--role=coach'` {
		t.Errorf("spawn = %q", last)
	}
	if (Daemons{}).ContainerRunning() {
		t.Error("no container configured = not running")
	}
}

func TestSpawnOnHostDetachesAndLogs(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "logs", "out.log")
	if err := SpawnOnHost("/bin/sh", []string{"-c", "echo spawned"}, log, map[string]string{"X": "1"}); err != nil {
		t.Skipf("no /bin/sh: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if b, _ := os.ReadFile(log); strings.Contains(string(b), "spawned") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("spawned process output not in log")
}

func TestAwakeIsSeparateFromListeners(t *testing.T) {
	var calls []string
	d := fake("darwin", &calls)
	if got := keys(d.Awakes()); !reflect.DeepEqual(got, []int{112}) {
		t.Errorf("awakes = %v (other projects and shells must not match)", got)
	}
	for pid := range d.HostDaemons() {
		if pid == 112 {
			t.Error("system:stop would kill the mouse mover with the listeners")
		}
	}
}

// The Windows install ships tether.exe; it must be recognised as this
// install's listener and mouse mover (it was not in v1.0.2).
func TestWindowsExeIsMatched(t *testing.T) {
	var calls []string
	d := fake("windows", &calls)
	main := keys(d.MainListeners())
	if !reflect.DeepEqual(main, []int{109, 115}) {
		t.Errorf("windows main listeners = %v, want [109 115]", main)
	}
	if got := keys(d.Awakes()); !reflect.DeepEqual(got, []int{116}) {
		t.Errorf("windows awakes = %v, want [116]", got)
	}
}
