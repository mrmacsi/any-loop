// Package daemons finds, starts and stops tether's background processes (the
// Telegram listeners and the auto-respond stand-in) on macOS, Linux and
// Windows, and in the app container when TETHER_APP_CONTAINER names a running
// one. Only this install's processes are matched, never another project's.
package daemons

import (
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/mrmacsi/any-loop/internal/proc"
)

// Runner runs a command line through the OS shell: exit code and output lines.
type Runner func(command string) (int, []string)

// Daemons manages one install's daemons.
type Daemons struct {
	CodeDir   string
	Container string // "" = none
	OS        string // runtime.GOOS value ("windows", "darwin", "linux")
	Run       Runner
	Self      int // this process's pid, never matched
}

// New is Daemons for codeDir on this machine.
func New(codeDir, container string) Daemons {
	return Daemons{CodeDir: codeDir, Container: container, OS: runtime.GOOS, Run: shellRunner, Self: os.Getpid()}
}

// daemonRegex: an entry (tether, tether-go, tether-go.exe; quoted or bare)
// followed by a daemon subcommand. Never matches poll:run.
var daemonRegex = regexp.MustCompile(`(?:"([^"]*tether(?:-go)?(?:\.exe)?)"|'([^']*tether(?:-go)?(?:\.exe)?)'|(\S*tether(?:-go)?(?:\.exe)?))\s+system:(listen|auto-respond)\b`)

// awakeRegex matches the mouse mover (tether awake:run). It is kept apart
// from the listeners: system:stop leaves it running unless asked.
var awakeRegex = regexp.MustCompile(`(?:"([^"]*tether(?:-go)?(?:\.exe)?)"|'([^']*tether(?:-go)?(?:\.exe)?)'|(\S*tether(?:-go)?(?:\.exe)?))\s+awake:run\b`)

const coachMarker = "--role=coach"

func (d Daemons) windows() bool { return d.OS == "windows" }

// HostDaemons are this install's daemon processes as pid -> command line.
func (d Daemons) HostDaemons() map[int]string {
	found := map[int]string{}
	for pid, args := range d.ProcessList() {
		if pid == d.Self || !runsTether(args) {
			continue
		}
		m := daemonRegex.FindStringSubmatch(args)
		if m == nil {
			continue
		}
		entry := m[1] + m[2] + m[3]
		if d.belongsHere(entry) {
			found[pid] = args
		}
	}
	return found
}

// Awakes are this install's mouse-mover processes (tether awake:run).
func (d Daemons) Awakes() map[int]string {
	found := map[int]string{}
	for pid, args := range d.ProcessList() {
		if pid == d.Self || !runsTether(args) {
			continue
		}
		if m := awakeRegex.FindStringSubmatch(args); m != nil && d.belongsHere(m[1]+m[2]+m[3]) {
			found[pid] = args
		}
	}
	return found
}

// StopAwake kills the mouse movers and returns the pids stopped, sorted.
func (d Daemons) StopAwake() []int {
	var stopped []int
	for pid := range d.Awakes() {
		if d.kill(pid) {
			stopped = append(stopped, pid)
		}
	}
	sort.Ints(stopped)
	return stopped
}

// MainListeners are the non-coach listeners.
func (d Daemons) MainListeners() map[int]string {
	return d.filter(func(args string) bool { return isListen(args) && !strings.Contains(args, coachMarker) })
}

// CoachListeners are the coach listeners.
func (d Daemons) CoachListeners() map[int]string {
	return d.filter(func(args string) bool { return isListen(args) && strings.Contains(args, coachMarker) })
}

func (d Daemons) filter(keep func(string) bool) map[int]string {
	out := map[int]string{}
	for pid, args := range d.HostDaemons() {
		if keep(args) {
			out[pid] = args
		}
	}
	return out
}

func isListen(args string) bool {
	m := daemonRegex.FindStringSubmatch(args)
	return m != nil && m[4] == "listen"
}

// runsTether: the process itself is PHP or the Go binary, so a shell or
// editor whose arguments merely mention `tether system:listen` never counts.
func runsTether(args string) bool {
	args = strings.TrimLeft(args, " ")
	var exe string
	if strings.HasPrefix(args, `"`) {
		end := strings.Index(args[1:], `"`)
		if end < 0 {
			return false
		}
		exe = args[1 : end+1]
	} else {
		exe, _, _ = strings.Cut(args, " ")
	}
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(exe, `\`, "/")))
	return regexp.MustCompile(`^(php[\d.]*|tether|tether-go)(\.exe)?$`).MatchString(base)
}

// belongsHere: the entry is this install's CLI (PHP entry or Go binary). A
// relative entry cannot be tied to a project, so it counts as ours.
func (d Daemons) belongsHere(entry string) bool {
	abs := strings.HasPrefix(entry, "/") || strings.HasPrefix(entry, `\`) || regexp.MustCompile(`^[A-Za-z]:[\\/]`).MatchString(entry)
	if !abs {
		return true
	}
	for _, own := range d.entries() {
		if d.windows() {
			if strings.EqualFold(strings.ReplaceAll(entry, "/", `\`), own) {
				return true
			}
		} else if entry == own {
			return true
		}
	}
	return false
}

func (d Daemons) entries() []string {
	dir := d.CodeDir
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	sep := "/"
	if d.windows() {
		sep = `\`
		dir = strings.ReplaceAll(dir, "/", `\`)
	}
	dir = strings.TrimRight(dir, `/\`)
	return []string{dir + sep + "tether", dir + sep + "tether.exe", dir + sep + "bin" + sep + "tether-go", dir + sep + "bin" + sep + "tether-go.exe"}
}

// ProcessList is every host process as pid -> full command line.
func (d Daemons) ProcessList() map[int]string {
	var lines []string
	if d.windows() {
		_, lines = d.Run("powershell -NoProfile -NonInteractive -EncodedCommand " +
			EncodePowerShell(`Get-CimInstance Win32_Process | ForEach-Object { "$($_.ProcessId) $($_.CommandLine)" }`))
	} else {
		_, lines = d.Run("ps -eo pid=,args= 2>/dev/null")
	}
	return ParseProcessLines(lines)
}

var processLine = regexp.MustCompile(`^\s*(\d+)\s+(.+)$`)

// ParseProcessLines reads "<pid> <command line>" rows.
func ParseProcessLines(lines []string) map[int]string {
	out := map[int]string{}
	for _, l := range lines {
		if m := processLine.FindStringSubmatch(l); m != nil {
			pid, _ := strconv.Atoi(m[1])
			out[pid] = strings.TrimSpace(m[2])
		}
	}
	return out
}

// Stop kills this install's daemons (coach listeners only when coachOnly)
// and returns the pids stopped, sorted.
func (d Daemons) Stop(coachOnly bool) []int {
	var targets map[int]string
	if coachOnly {
		targets = d.CoachListeners()
	} else {
		targets = d.HostDaemons()
	}
	var stopped []int
	for pid := range targets {
		if d.kill(pid) {
			stopped = append(stopped, pid)
		}
	}
	sort.Ints(stopped)
	return stopped
}

func (d Daemons) kill(pid int) bool {
	if d.windows() {
		code, _ := d.Run("taskkill /PID " + strconv.Itoa(pid) + " /T /F 2>NUL")
		return code == 0
	}
	if p, err := os.FindProcess(pid); err == nil {
		return terminate(p) == nil
	}
	return false
}

// ContainerRunning reports whether the app container exists and runs.
func (d Daemons) ContainerRunning() bool {
	if d.Container == "" {
		return false
	}
	code, lines := d.Run("docker ps --format " + quote("{{.Names}}") + " " + d.null())
	if code != 0 {
		return false
	}
	for _, l := range lines {
		if strings.TrimSpace(l) == d.Container {
			return true
		}
	}
	return false
}

// ContainerMainListenerRunning / ContainerCoachListenerRunning look inside
// the container.
func (d Daemons) ContainerMainListenerRunning() bool {
	return d.containerHas("grep '[t]ether.*listen' | grep -vq -- '" + coachMarker + "'")
}

func (d Daemons) ContainerCoachListenerRunning() bool {
	return d.containerHas("grep '[t]ether.*listen' | grep -q -- '" + coachMarker + "'")
}

func (d Daemons) containerHas(filter string) bool {
	if d.Container == "" {
		return false
	}
	code, _ := d.Run("docker exec " + quote(d.Container) + " bash -lc " + quote("ps -eo args | "+filter) + " " + d.null())
	return code == 0
}

// SpawnInContainer starts a detached tether command in the container.
func (d Daemons) SpawnInContainer(cli string, args []string, env map[string]string) bool {
	prefix := ""
	if len(env) > 0 {
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var pairs []string
		for _, k := range keys {
			pairs = append(pairs, quote(k+"="+env[k]))
		}
		prefix = "env " + strings.Join(pairs, " ") + " "
	}
	var qargs []string
	for _, a := range args {
		qargs = append(qargs, quote(a))
	}
	code, _ := d.Run("docker exec -d " + quote(d.Container) + " " + prefix + cli + " " + strings.Join(qargs, " "))
	return code == 0
}

// StopInContainer kills the daemons inside the container.
func (d Daemons) StopInContainer(coachOnly bool) bool {
	pattern := "tether.*(listen|auto-respond)"
	if coachOnly {
		pattern = "tether.*listen.*" + coachMarker
	}
	code, _ := d.Run("docker exec " + quote(d.Container) + " bash -lc " + quote("pkill -f '"+pattern+"'") + " " + d.null())
	return code == 0
}

// SpawnIn is SpawnOnHost with the working folder set to dir.
func SpawnIn(dir, exe string, args []string, logFile string) error {
	return spawn(dir, exe, args, logFile, nil)
}

// SpawnOnHost starts exe with args detached from this process and the
// agent's terminal, appending its output to logFile.
func SpawnOnHost(exe string, args []string, logFile string, env map[string]string) error {
	return spawn("", exe, args, logFile, env)
}

func spawn(dir, exe string, args []string, logFile string, env map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(logFile), 0o775); err != nil {
		return err
	}
	out, err := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// EncodePowerShell is the UTF-16LE base64 form -EncodedCommand expects.
func EncodePowerShell(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func (d Daemons) null() string {
	if d.windows() {
		return "2>NUL"
	}
	return "2>/dev/null"
}

// quote is a POSIX single-quoted argument (the commands run via sh or in a
// Linux container).
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func shellRunner(command string) (int, []string) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = proc.Command("cmd", "/C", command)
	} else {
		cmd = proc.Command("sh", "-c", command)
	}
	out, err := cmd.Output()
	code := 0
	if err != nil {
		code = 1
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		}
	}
	text := strings.TrimRight(string(out), "\r\n")
	if text == "" {
		return code, nil
	}
	return code, strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
}

// Describe lists pids for messages, e.g. "PID 12, 34".
func Describe(pids []int) string {
	parts := make([]string, len(pids))
	for i, p := range pids {
		parts[i] = strconv.Itoa(p)
	}
	return fmt.Sprintf("PID %s", strings.Join(parts, ", "))
}
