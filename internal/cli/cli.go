// Package cli is the command layer: argv parsing (positionals mixed with
// --flag and --flag=value) and the command registry.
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
	// CLI is how to run tether here, e.g. "tether/tether".
	CLI string
	// Short maps one-word names to commands ("start" -> "system:start").
	Short map[string]string
	// ShortHelp describes each short name in the command list.
	ShortHelp map[string]string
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

// Run executes argv (without the program name). No command, `list`, `help`,
// `--help` and `-h` print the command list.
func (k *Kernel) Run(args []string, stdio IO) int {
	name := "list"
	if len(args) > 0 {
		name = args[0]
	}
	switch name {
	case "list", "help", "--help", "-h":
		k.printList(stdio)
		return OK
	}
	name, args = k.resolve(name, args)
	cmd, ok := k.commands[name]
	if !ok {
		stdio.Error("Unknown command: " + name + ". Run `" + k.CLI + " list`.")
		return Error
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

// resolve turns the short forms into a command name: "awake stop" ->
// "awake:stop", then one-word names ("start" -> "system:start").
func (k *Kernel) resolve(name string, args []string) (string, []string) {
	if _, ok := k.commands[name]; ok || strings.Contains(name, ":") {
		return name, args
	}
	if len(args) > 1 && !strings.HasPrefix(args[1], "-") {
		if _, ok := k.commands[name+":"+args[1]]; ok {
			return name + ":" + args[1], append([]string{name + ":" + args[1]}, args[2:]...)
		}
	}
	if full, ok := k.Short[name]; ok {
		return full, append([]string{full}, args[1:]...)
	}
	return name, args
}

func (k *Kernel) printList(stdio IO) {
	stdio.Line("Tether CLI - " + k.CLI + " <command> [args] (--help per command)")
	stdio.Line("")
	if len(k.Short) > 0 {
		stdio.Line("SHORT NAMES (the long name works too)")
		var shorts []string
		for s := range k.Short {
			shorts = append(shorts, s)
		}
		sort.Strings(shorts)
		for _, s := range shorts {
			stdio.Line(fmt.Sprintf("  %-10s %s", s, k.ShortHelp[s]))
		}
		stdio.Line("")
	}
	groups := map[string][]Command{}
	for _, name := range k.Names() {
		group, _, _ := strings.Cut(name, ":")
		groups[group] = append(groups[group], k.commands[name])
	}
	var names []string
	for g := range groups {
		names = append(names, g)
	}
	sort.Strings(names)
	for _, g := range names {
		stdio.Line(strings.ToUpper(g))
		for _, c := range groups[g] {
			stdio.Line(fmt.Sprintf("  %-24s %s", c.Name(), c.Description()))
		}
		stdio.Line("")
	}
}
