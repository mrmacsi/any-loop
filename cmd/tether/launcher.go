package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/mrmacsi/any-loop/internal/proc"
)

// The installers also put a copy of tether on the PATH (Windows:
// %LOCALAPPDATA%\tether\bin, elsewhere ~/.local/bin), so `tether update`
// works without typing tether/tether. That copy has no docs/ next to it: it
// is a launcher that finds the project's own tether and runs it.

const noLauncherEnv = "TETHER_NO_LAUNCHER"

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "tether.exe"
	}
	return "tether"
}

// isInstall reports whether dir is a tether folder: the program next to
// docs/boot.coder.md.
func isInstall(dir string) bool {
	if st, err := os.Stat(filepath.Join(dir, "docs", "boot.coder.md")); err != nil || st.IsDir() {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, binaryName()))
	return err == nil && !st.IsDir()
}

// findProject looks in start and each parent for a tether install: the folder
// itself (you are inside it or in a source checkout), a tether/ subfolder, or
// any other direct subfolder (installed under another name).
func findProject(start string) (string, bool) {
	for dir := start; ; {
		if isInstall(dir) {
			return dir, true
		}
		if isInstall(filepath.Join(dir, "tether")) {
			return filepath.Join(dir, "tether"), true
		}
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				if e.IsDir() && isInstall(filepath.Join(dir, e.Name())) {
					return filepath.Join(dir, e.Name()), true
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// launch runs the project's tether when this binary is the PATH launcher.
// It returns false when this binary should handle the command itself.
func launch() (handled bool, code int) {
	if os.Getenv(noLauncherEnv) != "" || os.Getenv("TETHER_CODE_DIR") != "" {
		return false, 0
	}
	self, err := os.Executable()
	if err != nil {
		return false, 0
	}
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	if isInstall(filepath.Dir(self)) {
		return false, 0 // a real install, not the launcher
	}
	cwd, err := os.Getwd()
	if err != nil {
		return false, 0
	}
	dir, ok := findProject(cwd)
	if !ok {
		if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version") {
			return false, 0
		}
		fmt.Fprintln(os.Stderr, "No tether folder found here or above "+cwd+".")
		fmt.Fprintln(os.Stderr, "Run tether from your project folder (the one that holds the tether folder), or install it there first:")
		if runtime.GOOS == "windows" {
			fmt.Fprintln(os.Stderr, "  irm https://raw.githubusercontent.com/mrmacsi/any-loop/main/install.ps1 | iex")
		} else {
			fmt.Fprintln(os.Stderr, "  curl -fsSL https://raw.githubusercontent.com/mrmacsi/any-loop/main/install.sh | sh")
		}
		return true, 1
	}
	target := filepath.Join(dir, binaryName())
	if real, err := filepath.EvalSymlinks(target); err == nil && real == self {
		return false, 0
	}
	return true, run(target, os.Args[1:])
}

// run starts the project's tether with our stdio and returns its exit code.
func run(target string, args []string) int {
	cmd := proc.Command(target, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), noLauncherEnv+"=1")
	ignoreInterrupts() // Ctrl+C reaches the child too; let it decide
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		fmt.Fprintln(os.Stderr, "cannot run "+target+": "+err.Error())
		return 1
	}
	return 0
}
