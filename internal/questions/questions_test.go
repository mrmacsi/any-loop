package questions

import (
	"strings"
	"testing"

	"github.com/mrmacsi/any-loop/internal/jsonx"
)

func TestNormalize(t *testing.T) {
	v, _ := jsonx.Decode([]byte(`[
		"  plain question  ",
		{"id":7,"question":"Pick?","options":["a) x","b) y"],"task_id":"t-1","answered_by":"robot","human_only":"1","asked_at":""},
		{"question":"No id","answer":"yes","answered_by":"supervisor"},
		42
	]`))
	qs := Normalize(v)
	if len(qs) != 3 {
		t.Fatalf("questions = %d", len(qs))
	}
	if qs[0].String("question") != "plain question" || len(qs[0].String("id")) != 6 {
		t.Errorf("string form: %v", qs[0].Keys())
	}
	q := qs[1]
	if Cast(get(q, "id")) != "7" || q.String("task_id") != "t-1" || q.Array("options") == nil {
		t.Errorf("object form lost fields: %v", q.Keys())
	}
	if v, _ := q.Get("answered_by"); v != nil {
		t.Error("unknown answered_by should be null")
	}
	if v, _ := q.Get("asked_at"); v != nil {
		t.Error("empty asked_at should be null")
	}
	if !q.Bool("human_only") {
		t.Error("human_only \"1\" should be true")
	}
	if got := strings.Join(q.Keys(), ","); got != "id,question,recommendation,asked_at,answered_by,answer,answered_at,human_only,task_id,options" {
		t.Errorf("key order = %s", got)
	}
	if qs[2].String("answer") != "yes" || qs[2].String("answered_by") != "supervisor" {
		t.Error("answer fields not kept")
	}
	if Normalize("not a list") != nil {
		t.Error("non-list should give nothing")
	}
}
