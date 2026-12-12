package commands

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/env"
	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/logx"
	"github.com/mrmacsi/any-loop/internal/paths"
)

// testApp is an install in a temp dir with a fresh channel and no settings.
func testApp(t *testing.T) *app.App {
	t.Helper()
	dir := t.TempDir()
	layout := paths.Layout{CodeDir: filepath.Join(dir, "tether"), StateDir: filepath.Join(dir, "tether"), Root: dir}
	store := channel.Store{Path: filepath.Join(layout.StateDir, "tether.json")}
	if _, err := channel.Ensure(store.Path); err != nil {
		t.Fatal(err)
	}
	return &app.App{
		Layout: layout,
		Env:    env.NewWithLookup("", func(string) (string, bool) { return "", false }),
		Store:  store,
		Log:    logx.Logger{Dir: layout.LogsDir()},
	}
}

// run executes cmd with args and stdin, returning exit code, stdout and stderr.
func run(cmd cli.Command, stdin string, args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := cmd.Run(cli.ParseInput(args), cli.IO{Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errOut})
	return code, out.String(), errOut.String()
}

func readDoc(t *testing.T, a *app.App) *jsonx.Object {
	t.Helper()
	doc, err := a.Store.Read()
	if err != nil {
		t.Fatal(err)
	}
	return doc
}
