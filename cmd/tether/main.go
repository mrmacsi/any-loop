// Command tether is the tether CLI: one binary that bridges a coding agent
// and Telegram. It lives in the project's tether/ folder.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/commands"
	"github.com/mrmacsi/any-loop/internal/update"
)

// version is set at release build time (-X main.version=v1.2.3).
var version = "dev"

func main() {
	if exe, err := os.Executable(); err == nil {
		update.CleanOld(exe) // leftovers of a Windows update
	}
	if handled, code := launch(); handled {
		os.Exit(code)
	}
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println("tether " + version)
		return
	}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "update":
			os.Args[1] = "system:update"
		case "autostart":
			os.Args[1] = "system:autostart"
		case "status":
			os.Args[1] = "system:status"
		}
	}
	a := app.New(codeDir())
	a.Version = version
	k := cli.NewKernel(commands.All(a)...)
	k.Localize = a.Localize
	k.CLI = a.Layout.CLI()
	os.Exit(k.Run(os.Args[1:], cli.IO{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}))
}

// codeDir is the install folder: TETHER_CODE_DIR, else the folder holding
// the binary (its parent when the binary sits in bin/).
func codeDir() string {
	if v := os.Getenv("TETHER_CODE_DIR"); v != "" {
		return v
	}
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	dir := filepath.Dir(exe)
	if filepath.Base(dir) == "bin" {
		return filepath.Dir(dir)
	}
	return dir
}
