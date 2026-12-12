// Package paths resolves where tether's code, state and project live, using
// the same rules as the PHP CLI so both can run against one install.
package paths

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Lookup reads a process environment variable (os.LookupEnv in production).
type Lookup func(string) (string, bool)

// Layout is one install: the code folder (where docs/ and the CLI live), the
// state folder (channel, runtime/, logs/) and the project root.
type Layout struct {
	CodeDir  string
	StateDir string
	Root     string
}

// Detect builds the layout for an install whose code lives in codeDir.
// Root order: TETHER_ROOT; a code folder named .tether (older installs) or a
// parent holding .env -> the parent; a code folder holding .env -> the code
// folder itself (standalone checkout); otherwise the parent, since the
// documented install is a folder (any name, e.g. tether/) in the project.
// TETHER_DIR overrides the state folder (default: the code folder).
func Detect(codeDir string, lookup Lookup) Layout {
	code := realpath(codeDir)
	l := Layout{CodeDir: code, StateDir: code}

	if v, ok := lookup("TETHER_DIR"); ok && v != "" {
		l.StateDir = strings.TrimRight(v, `/\`)
	}

	if v, ok := lookup("TETHER_ROOT"); ok && v != "" {
		l.Root = strings.TrimRight(realpath(v), `/\`)
		return l
	}

	parent := filepath.Dir(code)
	switch {
	case filepath.Base(code) == ".tether", isFile(filepath.Join(parent, ".env")):
		l.Root = parent
	case isFile(filepath.Join(code, ".env")):
		l.Root = code
	default:
		l.Root = parent
	}
	return l
}

// RelDir is the code folder relative to the project root with forward
// slashes (e.g. "tether", ".tether", or "." when standalone); absolute when
// the code lives outside the root.
func (l Layout) RelDir() string {
	root := strings.TrimRight(filepath.ToSlash(l.Root), "/")
	code := strings.TrimRight(filepath.ToSlash(l.CodeDir), "/")
	if code == root {
		return "."
	}
	if strings.HasPrefix(code, root+"/") {
		return code[len(root)+1:]
	}
	return code
}

// Path is a path inside the code folder, relative to the project root.
func (l Layout) Path(sub string) string {
	rel := l.RelDir()
	sub = strings.TrimLeft(filepath.ToSlash(sub), "/")
	if rel == "." {
		if sub == "" {
			return "."
		}
		return sub
	}
	if sub == "" {
		return rel
	}
	return rel + "/" + sub
}

// CLI is the command that runs tether from the project root, e.g.
// tether/tether (./tether inside an any-loop checkout).
func (l Layout) CLI() string {
	if l.RelDir() == "." {
		return "./tether"
	}
	return l.Path("tether")
}

var winAbs = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

// IsAbs reports whether p is absolute on any OS: /unix, \\server\share or C:\.
func IsAbs(p string) bool {
	return p != "" && (p[0] == '/' || p[0] == '\\' || winAbs.MatchString(p))
}

// Resolve makes a possibly-relative path absolute against the project root.
func (l Layout) Resolve(p string) string {
	if IsAbs(p) {
		return p
	}
	return l.Root + "/" + p
}

// Channel is this window's channel file: TETHER_CHANNEL_FILE (resolved against
// the root) or tether.json in the state folder.
func (l Layout) Channel(lookup Lookup) string {
	if v, ok := lookup("TETHER_CHANNEL_FILE"); ok && v != "" {
		return l.Resolve(v)
	}
	return filepath.Join(l.StateDir, "tether.json")
}

// RuntimeDir holds script-managed state (offsets, poll state, task history).
func (l Layout) RuntimeDir() string { return filepath.Join(l.StateDir, "runtime") }

// LogsDir holds daemon logs.
func (l Layout) LogsDir() string { return filepath.Join(l.StateDir, "logs") }

// InboxDir holds images and files downloaded from Telegram.
func (l Layout) InboxDir() string { return filepath.Join(l.StateDir, "inbox") }

// OffsetFile is the Telegram getUpdates offset: TETHER_OFFSET_FILE or the default.
func (l Layout) OffsetFile(lookup Lookup) string {
	if v, ok := lookup("TETHER_OFFSET_FILE"); ok && v != "" {
		return l.Resolve(v)
	}
	return filepath.Join(l.RuntimeDir(), "telegram_offset.txt")
}

// EnvFile is the project's .env.
func (l Layout) EnvFile() string { return filepath.Join(l.Root, ".env") }

func realpath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}
