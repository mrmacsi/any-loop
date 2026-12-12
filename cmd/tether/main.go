// Command tether is the Go build of the tether CLI. During the port it is
// installed as bin/tether-go next to the PHP entry; the PHP entry runs it
// first and takes over when it answers NotPorted (exit 120).
package main

import (
	"os"
	"path/filepath"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/commands"
)

func main() {
	a := app.New(codeDir())
	k := cli.NewKernel(commands.All(a)...)
	k.Localize = a.Localize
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
