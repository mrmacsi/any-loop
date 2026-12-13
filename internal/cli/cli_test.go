package cli

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestParseInput(t *testing.T) {
	in := ParseInput([]string{"add", "Task A", "--status=analysing", "--force", "--result=done, all", "--empty="})
	if !reflect.DeepEqual(in.Positionals(), []string{"add", "Task A"}) {
		t.Errorf("positionals = %v", in.Positionals())
	}
	if in.Flag("status", "") != "analysing" || !in.Has("force") || in.Flag("force", "x") != "" {
		t.Error("flag values")
	}
	if in.Flag("result", "") != "done, all" || in.Flag("nope", "dflt") != "dflt" || !in.Has("empty") {
		t.Error("flag edge cases")
	}
	ids := ParseInput([]string{"a,b", " c ", "b", ","}).IDList()
	if !reflect.DeepEqual(ids, []string{"a", "b", "c"}) {
		t.Errorf("IDList = %v", ids)
	}
}

type echoCmd struct{}

func (echoCmd) Name() string        { return "echo:it" }
func (echoCmd) Description() string { return "Echo args." }
func (echoCmd) Usage() string       { return "php .tether/tether echo:it <text>" }
func (echoCmd) Run(in Input, io IO) int {
	io.Line(strings.Join(in.Positionals(), " "))
	return OK
}

func TestKernel(t *testing.T) {
	k := NewKernel(echoCmd{})
	k.Localize = func(s string) string { return strings.ReplaceAll(s, "php .tether/tether", "php tether/tether") }
	var out bytes.Buffer
	stdio := IO{Stdout: &out, Stderr: &out}

	if code := k.Run([]string{"echo:it", "hi", "there"}, stdio); code != OK || out.String() != "hi there\n" {
		t.Errorf("run = %d %q", code, out.String())
	}
	out.Reset()
	if code := k.Run([]string{"echo:it", "--help"}, stdio); code != OK || out.String() != "echo:it - Echo args.\nUsage: php tether/tether echo:it <text>\n" {
		t.Errorf("help = %d %q", code, out.String())
	}
	out.Reset()
	k.CLI = "tether/tether"
	if code := k.Run(nil, stdio); code != OK || !strings.Contains(out.String(), "ECHO\n  echo:it                  Echo args.") {
		t.Errorf("list = %d %q", code, out.String())
	}
	out.Reset()
	if code := k.Run([]string{"task:nope"}, stdio); code != Error || out.String() != "Unknown command: task:nope. Run `tether/tether list`.\n" {
		t.Errorf("unknown = %d %q", code, out.String())
	}
}

type nameCmd struct{ name string }

func (c nameCmd) Name() string      { return c.name }
func (nameCmd) Description() string { return "d" }
func (nameCmd) Usage() string       { return "u" }
func (c nameCmd) Run(in Input, o IO) int {
	o.Line(c.name + " " + strings.Join(in.Positionals(), ","))
	return OK
}

func TestShortNames(t *testing.T) {
	k := NewKernel(nameCmd{"system:start"}, nameCmd{"awake:start"}, nameCmd{"awake:stop"}, nameCmd{"hook:install"}, nameCmd{"hook:stop"})
	k.Short = map[string]string{"start": "system:start", "awake": "awake:start", "hook": "hook:install"}
	k.ShortHelp = map[string]string{"start": "start it", "awake": "mouse", "hook": "hook"}
	cases := map[string]string{
		"start":           "system:start ",
		"system:start":    "system:start ",
		"awake":           "awake:start ",
		"awake stop":      "awake:stop ",
		"awake --x":       "awake:start ",
		"hook on":         "hook:install on",
		"hook stop":       "hook:stop ",
		"start extra arg": "system:start extra,arg",
	}
	for args, want := range cases {
		var out bytes.Buffer
		code := k.Run(strings.Fields(args), IO{Stdout: &out, Stderr: &out})
		if code != OK || strings.TrimSpace(out.String()) != strings.TrimSpace(want) {
			t.Errorf("%q -> %d %q, want %q", args, code, out.String(), want)
		}
	}
	var out bytes.Buffer
	k.Run(nil, IO{Stdout: &out})
	if !strings.Contains(out.String(), "SHORT NAMES") || !strings.Contains(out.String(), "start      start it") {
		t.Errorf("list:\n%s", out.String())
	}
}
