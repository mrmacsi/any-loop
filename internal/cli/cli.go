// Package cli is the Go command layer: argv parsing with the PHP CLI's
// grammar, a command registry, and the "not ported" hand-off that lets the
// PHP entry run any command Go does not implement yet.
package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// Exit codes shared by every command.
const (
	OK      = 0
	Error   = 1
	Nothing = 2 // nothing to do: no unread, no change
	// NotPorted tells the PHP launcher to run the command itself. Returned
	// before any output or stdin read.
	NotPorted = 120
)

// Input is parsed argv after the command name: positionals mixed with
// --flag and --flag=value in any order.
type Input struct {
	positionals []string
	flags       map[string]string
	bare        map[string]bool
	order       []string
}

// ParseInput parses args.
func ParseInput(args []string) Input {
	in := Input{flags: map[string]string{}, bare: map[string]bool{}}
	for _, a := range args {
		if !strings.HasPrefix(a, "--") {
			in.positionals = append(in.positionals, a)
			continue
		}
		body := a[2:]
		key, value, hasValue := strings.Cut(body, "=")
		if _, seen := in.flags[key]; !seen {
			in.order = append(in.order, key)
		}
		in.flags[key] = value
		in.bare[key] = !hasValue
	}
	return in
}

// Positionals returns the non-flag arguments.
func (in Input) Positionals() []string { return in.positionals }

// Has reports whether --name was given (with or without a value).
func (in Input) Has(name string) bool { _, ok := in.flags[name]; return ok }

// Flag returns the value of --name=value ("" for a bare --name), or def.
func (in Input) Flag(name, def string) string {
	v, ok := in.flags[name]
	if !ok {
		return def
	}
	return v
}

// IDList splits positionals on commas, trims, drops blanks and duplicates.
func (in Input) IDList() []string {
	seen := map[string]bool{}
	var ids []string
	for _, p := range in.positionals {
		for _, id := range strings.Split(p, ",") {
			id = strings.TrimSpace(id)
			if id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// IO is where a command reads and writes.
type IO struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Line writes text and a newline to stdout.
func (o IO) Line(text string) { fmt.Fprintln(o.Stdout, text) }

// Error writes text and a newline to stderr.
func (o IO) Error(text string) { fmt.Fprintln(o.Stderr, text) }

// Command is one CLI command.
type Command interface {
	Name() string
	Description() string
	Usage() string
	Run(in Input, io IO) int
}

// Kernel dispatches argv to registered commands.
type Kernel struct {
	commands map[string]Command
	// Localize rewrites usage text for the real install path.
	Localize func(string) string
}

// NewKernel registers cmds.
func NewKernel(cmds ...Command) *Kernel {
	k := &Kernel{commands: map[string]Command{}}
	for _, c := range cmds {
		k.commands[c.Name()] = c
	}
	return k
}

// Names lists the registered commands, sorted.
func (k *Kernel) Names() []string {
	names := make([]string, 0, len(k.commands))
	for n := range k.commands {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Run executes argv (without the program name). Anything Go does not
// implement, including `list` and unknown commands, returns NotPorted so the
// PHP CLI can answer it.
func (k *Kernel) Run(args []string, stdio IO) int {
	if len(args) == 0 {
		return NotPorted
	}
	cmd, ok := k.commands[args[0]]
	if !ok {
		return NotPorted
	}
	in := ParseInput(args[1:])
	if in.Has("help") {
		usage := cmd.Usage()
		if k.Localize != nil {
			usage = k.Localize(usage)
		}
		stdio.Line(cmd.Name() + " - " + cmd.Description())
		stdio.Line("Usage: " + usage)
		return OK
	}
	return cmd.Run(in, stdio)
}
