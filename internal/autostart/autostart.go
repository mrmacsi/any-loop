// Package autostart registers "tether system:start" to run when the user logs
// in, so the listener and the mouse mover come back after a reboot:
// a LaunchAgent on macOS, the per-user Run registry key on Windows, and an
// XDG autostart entry on Linux. Nothing needs admin rights.
package autostart

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mrmacsi/any-loop/internal/proc"
)

// Entry is one project's login item.
type Entry struct {
	GOOS string
	Exe  string // the project's tether program
	Root string // the project folder
	Log  string // where system:start's output goes
	Home string // the user's home folder
	Path string // PATH for the login item (macOS)
	// Run runs a command and returns its combined output (launchctl).
	Run func(name string, args ...string) (string, error)
	// Reg is the Windows Run key; nil uses the registry itself (no reg.exe).
	Reg RunKey
}

// RunKey reads and writes values of the per-user Run key (Windows).
type RunKey interface {
	Get(name string) (string, bool)
	Set(name, value string) error
	Delete(name string) error
}

func (e Entry) reg() RunKey {
	if e.Reg != nil {
		return e.Reg
	}
	return nativeRunKey{}
}

// ID names the login item: readable, and unique per project folder.
func (e Entry) ID() string {
	sum := sha256.Sum256([]byte(e.Root))
	base := regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(filepath.Base(e.Root)), "-")
	base = strings.Trim(base, "-")
	if base == "" {
		base = "project"
	}
	return "tether-" + base + "-" + hex.EncodeToString(sum[:])[:8]
}

// File is where the login item lives ("" on Windows: the registry).
func (e Entry) File() string {
	switch e.GOOS {
	case "darwin":
		return filepath.Join(e.Home, "Library", "LaunchAgents", "com.anyloop."+e.ID()+".plist")
	case "windows":
		return ""
	default:
		return filepath.Join(e.Home, ".config", "autostart", e.ID()+".desktop")
	}
}

// runKey is the per-user Run key, under HKEY_CURRENT_USER.
const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// Content is the login item file (macOS plist or Linux .desktop), or the
// registry command line on Windows.
func (e Entry) Content() string {
	switch e.GOOS {
	case "darwin":
		return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>com.anyloop.` + xmlEscape(e.ID()) + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlEscape(e.Exe) + `</string>
		<string>system:start</string>
	</array>
	<key>WorkingDirectory</key>
	<string>` + xmlEscape(e.Root) + `</string>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>` + xmlEscape(e.Path) + `</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>AbandonProcessGroup</key>
	<true/>
	<key>StandardOutPath</key>
	<string>` + xmlEscape(e.Log) + `</string>
	<key>StandardErrorPath</key>
	<string>` + xmlEscape(e.Log) + `</string>
</dict>
</plist>
`
	case "windows":
		return `"` + e.Exe + `" system:start`
	default:
		return "[Desktop Entry]\nType=Application\nName=tether (" + filepath.Base(e.Root) + ")\n" +
			"Comment=Starts the tether listener and mouse mover\n" +
			"Exec=sh -c " + shQuote("cd "+shQuote(e.Root)+" && exec "+shQuote(e.Exe)+" system:start >>"+shQuote(e.Log)+" 2>&1") + "\n" +
			"Terminal=false\nX-GNOME-Autostart-enabled=true\n"
	}
}

// Enabled reports whether the login item is registered.
func (e Entry) Enabled() bool {
	if e.GOOS == "windows" {
		_, ok := e.reg().Get(e.ID())
		return ok
	}
	_, err := os.Stat(e.File())
	return err == nil
}

// Enable registers the login item (replacing an older one).
func (e Entry) Enable() error {
	if e.Exe == "" || e.Root == "" {
		return errors.New("cannot find the tether program or the project folder")
	}
	if e.GOOS == "windows" {
		if err := e.reg().Set(e.ID(), e.Content()); err != nil {
			return fmt.Errorf("could not add the sign-in entry: %v", err)
		}
		return nil
	}
	file := e.File()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(e.Content()), 0o644)
}

// Disable removes the login item. It does not stop what is running now.
func (e Entry) Disable() error {
	if e.GOOS == "windows" {
		if !e.Enabled() {
			return nil
		}
		if err := e.reg().Delete(e.ID()); err != nil {
			return fmt.Errorf("could not remove the sign-in entry: %v", err)
		}
		return nil
	}
	if e.GOOS == "darwin" && e.Run != nil {
		// Forget the loaded job too; harmless when it was never loaded.
		e.Run("launchctl", "bootout", fmt.Sprintf("gui/%d/com.anyloop.%s", os.Getuid(), e.ID()))
	}
	err := os.Remove(e.File())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Describe says, in plain words, what runs at login.
func (e Entry) Describe() string {
	switch e.GOOS {
	case "darwin":
		return "macOS login item (LaunchAgent): " + e.File()
	case "windows":
		return `Windows sign-in (registry HKCU\...\Run, value ` + e.ID() + ")"
	default:
		return "desktop login (autostart entry): " + e.File()
	}
}

// ExecRun runs a real command.
func ExecRun(name string, args ...string) (string, error) {
	out, err := proc.Command(name, args...).CombinedOutput()
	return string(out), err
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
