// Package status builds the @status card: one Telegram message with the
// state of this computer's tether (listener, mouse mover, agent, task,
// battery, disk, git and autostart).
package status

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/proc"
)

// Battery is the charge state; OK is false on machines without a battery.
type Battery struct {
	Percent int
	State   string // charging, discharging, charged, on power
	OK      bool
}

func (b Battery) String() string {
	if !b.OK {
		return "no battery (mains power)"
	}
	if b.State == "" {
		return fmt.Sprintf("%d%%", b.Percent)
	}
	return fmt.Sprintf("%d%%, %s", b.Percent, b.State)
}

var pmsetRe = regexp.MustCompile(`(\d+)%;\s*([a-zA-Z ]+?);`)

// ParsePmset reads macOS "pmset -g batt" output.
func ParsePmset(out string) Battery {
	m := pmsetRe.FindStringSubmatch(out)
	if m == nil {
		return Battery{}
	}
	n, _ := strconv.Atoi(m[1])
	state := strings.TrimSpace(m[2])
	if state == "AC attached" || state == "finishing charge" {
		state = "on power"
	}
	return Battery{Percent: n, State: state, OK: true}
}

// ParseWindowsBattery reads "<percent> <BatteryStatus>" from Win32_Battery
// (status 2 = on mains power, 1 = discharging, 3 = fully charged, 6-9 =
// charging).
func ParseWindowsBattery(out string) Battery {
	f := strings.Fields(out)
	if len(f) < 1 {
		return Battery{}
	}
	n, err := strconv.Atoi(f[0])
	if err != nil {
		return Battery{}
	}
	b := Battery{Percent: n, OK: true}
	if len(f) > 1 {
		switch f[1] {
		case "1":
			b.State = "discharging"
		case "2":
			b.State = "on power"
		case "3":
			b.State = "charged"
		case "6", "7", "8", "9":
			b.State = "charging"
		}
	}
	return b
}

// ParseLinuxBattery reads /sys/class/power_supply/BAT*/capacity and status.
func ParseLinuxBattery(capacity, state string) Battery {
	n, err := strconv.Atoi(strings.TrimSpace(capacity))
	if err != nil {
		return Battery{}
	}
	return Battery{Percent: n, State: strings.ToLower(strings.TrimSpace(state)), OK: true}
}

// Disk is free and total bytes of one volume.
type Disk struct {
	Free, Total uint64
	OK          bool
}

func (d Disk) String() string {
	if !d.OK {
		return "unknown"
	}
	return fmt.Sprintf("%s free of %s", Size(d.Free), Size(d.Total))
}

// Size renders bytes as GB (or MB below 1 GB).
func Size(b uint64) string {
	const gb = 1 << 30
	if b >= gb {
		return fmt.Sprintf("%.0f GB", float64(b)/gb)
	}
	return fmt.Sprintf("%.0f MB", float64(b)/(1<<20))
}

// Git is the repository state of the project folder.
type Git struct {
	Branch   string
	Changed  int
	LastSubj string
	LastWhen string
	OK       bool
}

func (g Git) String() string {
	if !g.OK {
		return "not a git repository"
	}
	s := g.Branch
	switch g.Changed {
	case 0:
		s += ", clean"
	case 1:
		s += ", 1 changed file"
	default:
		s += fmt.Sprintf(", %d changed files", g.Changed)
	}
	if g.LastSubj != "" {
		s += fmt.Sprintf(`; last commit %s: "%s"`, g.LastWhen, Clip(g.LastSubj, 60))
	}
	return s
}

// ReadGit asks git about root.
func ReadGit(root string) Git {
	run := func(args ...string) (string, error) {
		out, err := proc.Command("git", append([]string{"-C", root}, args...)...).Output()
		return strings.TrimSpace(string(out)), err
	}
	branch, err := run("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return Git{}
	}
	g := Git{Branch: branch, OK: true}
	if out, err := run("status", "--porcelain"); err == nil && out != "" {
		g.Changed = len(strings.Split(out, "\n"))
	}
	if out, err := run("log", "-1", "--format=%s%x00%cr"); err == nil {
		if parts := strings.SplitN(out, "\x00", 2); len(parts) == 2 {
			g.LastSubj, g.LastWhen = parts[0], parts[1]
		}
	}
	return g
}

// Ago renders how long ago t was, roughly ("just now", "5m ago", "2h 3m ago").
func Ago(now, t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return Duration(now.Sub(t)) + " ago"
}

// Duration renders d roughly: "45s", "5m", "2h 3m", "3d 4h".
func Duration(d time.Duration) string {
	switch {
	case d < 0:
		d = 0
		fallthrough
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
}

// Clip shortens s to n runes with "...".
func Clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}
