package commands

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/daemons"
	"github.com/mrmacsi/any-loop/internal/proc"
	"github.com/mrmacsi/any-loop/internal/voice"
)

// SystemUninstall is system:uninstall: remove everything tether put on this
// computer, so nothing is left behind.
type SystemUninstall struct{ A *app.App }

func (SystemUninstall) Name() string { return "system:uninstall" }
func (SystemUninstall) Description() string {
	return "Remove tether from this computer: listener, mouse mover, autostart, Stop hook, voice tools it installed, the tether command and the tether folder."
}
func (SystemUninstall) Usage() string { return "tether uninstall [--yes] [--keep-env]" }

// installedFile records what tether installed outside its own folder
// (voice:setup's Homebrew packages), so uninstall removes exactly that.
func installedFile(a *app.App) string {
	return filepath.Join(a.Layout.RuntimeDir(), "installed.json")
}

type installed struct {
	Brew []string `json:"brew,omitempty"`
}

func loadInstalled(a *app.App) installed {
	var in installed
	if raw, err := os.ReadFile(installedFile(a)); err == nil {
		json.Unmarshal(raw, &in)
	}
	return in
}

// recordBrew notes Homebrew packages voice:setup installed.
func recordBrew(a *app.App, pkgs []string) {
	in := loadInstalled(a)
	for _, p := range pkgs {
		if !contains(in.Brew, p) {
			in.Brew = append(in.Brew, p)
		}
	}
	raw, _ := json.MarshalIndent(in, "", "  ")
	os.MkdirAll(filepath.Dir(installedFile(a)), 0o775)
	os.WriteFile(installedFile(a), raw, 0o644)
}

func (c SystemUninstall) Run(in cli.Input, o cli.IO) int {
	a := c.A
	dedicated := a.Layout.CodeDir != a.Layout.Root
	o.Line("This removes tether from this computer:")
	o.Line("  - stops the listener and the mouse mover, turns autostart off")
	o.Line("  - removes the Stop hook from .claude/settings.local.json")
	if b := loadInstalled(a).Brew; len(b) > 0 {
		o.Line("  - uninstalls what voice setup installed: brew " + strings.Join(b, " "))
	}
	o.Line("  - removes the 'tether' command (" + launcherPath() + ")")
	if dedicated {
		o.Line("  - deletes " + a.Layout.CodeDir + " (program, messages, tasks, logs, voice model)")
	}
	if !in.Has("keep-env") && tetherOnlyEnv(a.Layout.EnvFile()) {
		o.Line("  - deletes " + a.Layout.EnvFile() + " (only tether settings in it)")
	}
	o.Line("Your project's own files are never touched.")
	if !in.Has("yes") && !confirm(o) {
		o.Line("Cancelled. Nothing was changed.")
		return cli.Error
	}

	var left []string
	// 1. Everything that runs.
	stopDaemons(a, false, nil)
	daemonsFor(a).StopAwake()
	removePresence(a, o)
	o.Line("Stopped the listener and the mouse mover.")

	// 2. Start at login.
	if e := autostartEntry(a); e.Enabled() {
		if err := e.Disable(); err != nil {
			left = append(left, "autostart: "+err.Error()+" (run: tether autostart off)")
		} else {
			o.Line("Autostart: off.")
		}
	}

	// 3. The Stop hook (and the settings file if that was all it held).
	file := hookSettingsFile(a)
	if hasStopHook(file) {
		if _, err := setStopHook(file, stopHookCommand(), false); err != nil {
			left = append(left, "Stop hook in "+file+": "+err.Error())
		} else {
			o.Line("Stop hook: removed.")
			removeIfEmptySettings(file)
		}
	}

	// 4. Tools tether installed elsewhere.
	if pkgs := loadInstalled(a).Brew; len(pkgs) > 0 && runtime.GOOS == "darwin" {
		brew, err := exec.LookPath("brew")
		if err != nil {
			brew = "/opt/homebrew/bin/brew"
		}
		cmd := proc.Command(brew, append([]string{"uninstall"}, pkgs...)...)
		cmd.Stdout, cmd.Stderr = o.Stdout, o.Stdout
		if err := cmd.Run(); err != nil {
			left = append(left, "brew uninstall "+strings.Join(pkgs, " ")+" failed; run it yourself")
		} else {
			o.Line("Uninstalled: " + strings.Join(pkgs, " ") + ".")
		}
	}
	// Tools found on this computer that tether did not install: name them.
	t := voice.Find(func(k string) (string, bool) { return a.Env.Get(k) }, a.Layout.StateDir)
	for _, tool := range []string{t.FFmpeg, t.Bin} {
		if tool != "" && !strings.HasPrefix(tool, a.Layout.StateDir) && !installedByTether(a, tool) {
			left = append(left, tool+" was not installed by tether (kept)"+removeHint(tool))
		}
	}

	// 5. The .env with only tether settings.
	if !in.Has("keep-env") && tetherOnlyEnv(a.Layout.EnvFile()) {
		if err := os.Remove(a.Layout.EnvFile()); err == nil {
			o.Line("Deleted " + a.Layout.EnvFile() + ".")
		}
	} else if _, err := os.Stat(a.Layout.EnvFile()); err == nil {
		left = append(left, a.Layout.EnvFile()+" (has other settings too, or --keep-env): remove the TELEGRAM_ and TETHER_ lines yourself")
	}

	// 6. The tether command and the tether folder. A running program cannot
	// be deleted on Windows, so a hidden helper deletes them once this exits.
	var dirs []string
	launcher := launcherPath()
	if runtime.GOOS == "windows" {
		if dir := filepath.Dir(filepath.Dir(launcher)); isDir(dir) {
			dirs = append(dirs, dir) // %LOCALAPPDATA%\tether
		}
		if removeUserPath(filepath.Dir(launcher)) {
			o.Line("Removed the tether folder from your PATH.")
		}
	} else if isTetherLauncher(launcher) {
		if err := os.Remove(launcher); err == nil {
			o.Line("Removed the tether command (" + launcher + ").")
		}
	}
	if dedicated {
		dirs = append(dirs, a.Layout.CodeDir)
		if a.Layout.StateDir != a.Layout.CodeDir {
			dirs = append(dirs, a.Layout.StateDir)
		}
	} else {
		left = append(left, a.Layout.CodeDir+" is a source checkout of tether itself: delete it yourself if you want")
	}
	if len(dirs) > 0 {
		if runtime.GOOS == "windows" {
			if err := deleteLater(dirs); err != nil {
				left = append(left, "could not delete "+strings.Join(dirs, ", ")+": "+err.Error())
			} else {
				o.Line("Deleting " + strings.Join(dirs, ", ") + " in a few seconds (after tether exits).")
			}
		} else {
			for _, d := range dirs {
				if err := os.RemoveAll(d); err != nil {
					left = append(left, d+": "+err.Error())
				} else {
					o.Line("Deleted " + d + ".")
				}
			}
		}
	}

	o.Line("")
	if len(left) == 0 {
		o.Line("Done: nothing of tether is left on this computer.")
	} else {
		o.Line("Done. Not removed:")
		for _, l := range left {
			o.Line("  - " + l)
		}
	}
	o.Line("Optional: in Telegram, message @BotFather and send /deletebot to delete the bot.")
	return cli.OK
}

func confirm(o cli.IO) bool {
	o.Line("")
	o.Line("Type yes to remove it all: ")
	if o.Stdin == nil {
		return false
	}
	line, _ := bufio.NewReader(o.Stdin).ReadString('\n')
	return strings.EqualFold(strings.TrimSpace(line), "yes")
}

// launcherPath is where the installer put the 'tether' command.
func launcherPath() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(os.Getenv("LOCALAPPDATA"), "tether", "bin", "tether.exe")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "bin", "tether")
}

// isTetherLauncher checks the file really is tether before deleting it.
func isTetherLauncher(path string) bool {
	if _, err := os.Stat(path); err != nil {
		return false
	}
	cmd := proc.Command(path, "version")
	cmd.Env = append(os.Environ(), "TETHER_NO_LAUNCHER=1")
	out, err := cmd.Output()
	return err == nil && strings.HasPrefix(strings.TrimSpace(string(out)), "tether ")
}

// tetherOnlyEnv reports a .env whose settings are all tether's own.
func tetherOnlyEnv(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key := strings.TrimSpace(strings.TrimPrefix(strings.SplitN(line, "=", 2)[0], "export "))
		if !strings.HasPrefix(key, "TELEGRAM_") && !strings.HasPrefix(key, "TETHER_") {
			return false
		}
	}
	return true
}

// brewPackage is the Homebrew package a voice tool comes from.
func brewPackage(tool string) string {
	base := filepath.Base(tool)
	if strings.HasPrefix(base, "whisper") {
		return "whisper-cpp"
	}
	return base
}

func installedByTether(a *app.App, tool string) bool {
	return contains(loadInstalled(a).Brew, brewPackage(tool))
}

func removeHint(tool string) string {
	switch {
	case strings.Contains(strings.ToLower(tool), "winget") || strings.Contains(tool, "Gyan.FFmpeg"):
		return "; remove it with: winget uninstall Gyan.FFmpeg"
	case strings.Contains(tool, "/homebrew/") || strings.Contains(tool, "/Cellar/"):
		return "; remove it with: brew uninstall " + brewPackage(tool)
	}
	return ""
}

func removeIfEmptySettings(file string) {
	if raw, err := os.ReadFile(file); err == nil && strings.TrimSpace(string(raw)) == "{}" {
		os.Remove(file)
		os.Remove(filepath.Dir(file)) // only if empty
	}
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// removeUserPath takes dir off the user PATH (Windows).
func removeUserPath(dir string) bool {
	script := `$d = '` + strings.ReplaceAll(dir, "'", "''") + `'; ` +
		`$p = [Environment]::GetEnvironmentVariable('Path', 'User'); ` +
		`if ($p -and (($p -split ';') -contains $d)) { ` +
		`[Environment]::SetEnvironmentVariable('Path', (($p -split ';') | Where-Object { $_ -and $_ -ne $d }) -join ';', 'User'); 'removed' }`
	out, err := proc.Command("powershell", "-NoProfile", "-NonInteractive", "-EncodedCommand", daemons.EncodePowerShell(script)).Output()
	return err == nil && strings.Contains(string(out), "removed")
}

// deleteLater removes dirs from a hidden, detached helper once this process
// (and the launcher that started it) have exited. PowerShell with an encoded
// script avoids cmd's quoting rules; it retries while files are still in use.
func deleteLater(dirs []string) error {
	quoted := make([]string, len(dirs))
	for i, d := range dirs {
		quoted[i] = "'" + strings.ReplaceAll(d, "'", "''") + "'"
	}
	script := "Start-Sleep -Seconds 3; foreach ($d in @(" + strings.Join(quoted, ",") + ")) { " +
		"for ($i = 0; $i -lt 30 -and (Test-Path -LiteralPath $d); $i++) { " +
		"try { Remove-Item -LiteralPath $d -Recurse -Force -ErrorAction Stop } catch { Write-Output (\"retry \" + $d + \": \" + $_.Exception.Message) }; " +
		"if (Test-Path -LiteralPath $d) { Start-Sleep -Seconds 1 } }; " +
		"if (Test-Path -LiteralPath $d) { Write-Output (\"left \" + $d) } else { Write-Output (\"deleted \" + $d) } }"
	log, err := os.OpenFile(filepath.Join(os.TempDir(), "tether-uninstall.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-EncodedCommand", daemons.EncodePowerShell(script))
	cmd.Dir = os.TempDir()
	cmd.Stdout, cmd.Stderr = log, log
	hiddenConsole(cmd) // its own hidden console: PowerShell needs one
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
