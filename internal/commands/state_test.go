package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/jsonx"
)

func TestStateWriteKeepsQuestionTimingAndAnswers(t *testing.T) {
	a := testApp(t)
	w := StateWrite{a}

	first := `{"status":"awaiting_user","questions_for_user":[{"id":"q1","question":"Pick?","asked_at":"2026-01-01T00:00:00+00:00"}]}`
	if code, out, _ := run(w, first); code != cli.OK || !strings.Contains(out, "status, questions_for_user") {
		t.Fatalf("first write = %d %q", code, out)
	}
	a.Store.Mutate(func(d *jsonx.Object) error {
		q := d.Array("questions_for_user")[0].(*jsonx.Object)
		q.Set("answered_by", "supervisor").Set("answer", "a")
		return nil
	})

	// Same id + text, new asked_at: the original clock and the answer survive.
	run(w, `{"questions_for_user":[{"id":"q1","question":"Pick?","asked_at":"2026-06-06T00:00:00+00:00"},{"id":"q2","question":"New?"}]}`)
	qs := readDoc(t, a).Array("questions_for_user")
	q1 := qs[0].(*jsonx.Object)
	if q1.String("asked_at") != "2026-01-01T00:00:00+00:00" || q1.String("answered_by") != "supervisor" || q1.String("answer") != "a" {
		t.Errorf("q1 lost timing or answer: %v", q1.Keys())
	}
	if len(qs) != 2 {
		t.Errorf("questions = %d", len(qs))
	}

	// Changed text = a new ask: keeps the proposed timing, no old answer.
	run(w, `{"questions_for_user":[{"id":"q1","question":"Pick again?","asked_at":"2026-07-07T00:00:00+00:00"}]}`)
	q1 = readDoc(t, a).Array("questions_for_user")[0].(*jsonx.Object)
	if q1.String("asked_at") != "2026-07-07T00:00:00+00:00" || q1.String("answer") != "" {
		t.Errorf("changed question kept old state")
	}
}

func TestStateWriteMergesAgentsAndIgnoresOtherKeys(t *testing.T) {
	a := testApp(t)
	a.Store.Mutate(func(d *jsonx.Object) error {
		d.Object("agents").Set("coder", jsonx.NewObject().Set("last_seen", "x").Set("keep", true))
		return nil
	})
	code, out, _ := run(StateWrite{a}, `{"agents":{"coder":{"last_seen":"y"}},"tasks":["hijack"],"user_communications":[]}`)
	if code != cli.OK || !strings.Contains(out, "Applied agent fields: agents.") {
		t.Fatalf("write = %d %q", code, out)
	}
	doc := readDoc(t, a)
	coder := doc.Object("agents").Object("coder")
	if coder.String("last_seen") != "y" || !coder.Bool("keep") {
		t.Errorf("agents not deep-merged: %v", coder.Keys())
	}
	if len(doc.Array("tasks")) != 0 {
		t.Error("tasks is not agent-owned and must not change")
	}
}

func TestStateWriteErrors(t *testing.T) {
	a := testApp(t)
	w := StateWrite{a}
	cases := []struct {
		stdin string
		args  []string
		want  string
	}{
		{"", nil, "No proposal JSON provided"},
		{"not json", nil, "Proposal is not valid JSON."},
		{`"just a string"`, nil, "Proposal is not valid JSON."},
		{"", []string{"--from=/nope/x.json"}, "Proposal file not found: /nope/x.json"},
	}
	for _, c := range cases {
		code, _, errOut := run(w, c.stdin, c.args...)
		if code != cli.Error || !strings.Contains(errOut, c.want) {
			t.Errorf("stdin %q args %v = %d %q", c.stdin, c.args, code, errOut)
		}
	}
	if code, out, _ := run(w, `[1,2]`); code != cli.OK || !strings.Contains(out, "(none)") {
		t.Errorf("JSON list = %d %q", code, out)
	}

	from := filepath.Join(t.TempDir(), "p.json")
	os.WriteFile(from, []byte(`{"status":"working"}`), 0o644)
	if code, _, _ := run(w, "", "--from="+from); code != cli.OK || readDoc(t, a).String("status") != "working" {
		t.Error("--from file not applied")
	}

	os.WriteFile(a.Store.Path, []byte("broken"), 0o644)
	if code, _, errOut := run(w, `{"status":"x"}`); code != cli.Error || !strings.Contains(errOut, "Failed to update channel") {
		t.Errorf("broken channel = %d %q", code, errOut)
	}
}
