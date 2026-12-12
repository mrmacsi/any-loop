// Package app wires one tether install together: where it lives, its
// settings, its channel and its log, as every Go command needs them.
package app

import (
	"os"
	"strings"

	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/env"
	"github.com/mrmacsi/any-loop/internal/logx"
	"github.com/mrmacsi/any-loop/internal/paths"
)

// App is one install's context.
type App struct {
	Layout paths.Layout
	Env    *env.Env
	Store  channel.Store
	Log    logx.Logger
	// Version is the release this binary was built as ("dev" otherwise).
	Version string
}

// New builds the context for the install whose code lives in codeDir.
// TETHER_DIR and TETHER_CHANNEL_FILE may also come from .env, as in PHP.
func New(codeDir string) *App {
	layout := paths.Detect(codeDir, os.LookupEnv)
	e := env.New(layout.EnvFile())
	if v, ok := e.Get("TETHER_DIR"); ok {
		layout.StateDir = strings.TrimRight(v, `/\`)
	}
	return &App{
		Layout: layout,
		Env:    e,
		Store:  channel.Store{Path: layout.Channel(e.Get)},
		Log:    logx.Logger{Dir: layout.LogsDir()},
	}
}

// Localize rewrites a usage string written for `php .tether/tether` to this
// install's real command.
func (a *App) Localize(s string) string {
	return strings.ReplaceAll(s, "php .tether/tether", a.Layout.CLI())
}
