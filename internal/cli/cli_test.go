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
