package notifier

import (
	"strings"
	"testing"

	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/telegram"
)

func TestSplitAt(t *testing.T) {
	if h, r := SplitAt("short", 10); h != "short" || r != "" {
		t.Errorf("short = %q %q", h, r)
	}
	// Newline past half the limit: break there.
	h, r := SplitAt("aaaaaaa\nbbbbbbbbbb", 10)
	if h != "aaaaaaa" || r != "bbbbbbbbbb" {
		t.Errorf("newline split = %q %q", h, r)
	}
	// Newline too early: hard cut at the limit.
	h, r = SplitAt("a\nbbbbbbbbbbbbbb", 10)
	if h != "a\nbbbbbbbb" || r != "bbbbbb" {
		t.Errorf("hard cut = %q %q", h, r)
	}
	// Counts characters, not bytes.
	h, _ = SplitAt(strings.Repeat("é", 12), 10)
	if len([]rune(h)) != 10 {
		t.Errorf("rune split = %d runes", len([]rune(h)))
	}
}

func TestQuestionOptions(t *testing.T) {
	q, _ := jsonx.DecodeObject([]byte(`{"options":["left",{"label":"right"},{"key":"z","label":"zed"},7,{"nolabel":1},"last"]}`))
	got := QuestionOptions(q)
	want := []Option{{"a", "left"}, {"b", "right"}, {"z", "zed"}, {"d", "last"}}
	if len(got) != len(want) {
		t.Fatalf("options = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("option %d = %v, want %v", i, got[i], want[i])
		}
	}
	lettered, _ := jsonx.DecodeObject([]byte(`{"options":["a) left","B)right","c)"]}`))
	if got := QuestionOptions(lettered); got[0].Label != "left" || got[1].Label != "right" || got[2].Label != "" {
		t.Errorf("lettered labels = %v", got)
	}
	keyed, _ := jsonx.DecodeObject([]byte(`{"options":{"x":"Ex","0":"zero"}}`))
	if got := QuestionOptions(keyed); len(got) != 2 || got[0].Key != "x" || got[1].Key != "b" {
		t.Errorf("keyed options = %v", got)
	}
}

func TestDescribeFailure(t *testing.T) {
	r := &telegram.Response{Status: 400, Body: map[string]any{"error_code": float64(403), "description": "Forbidden: bot was blocked by the user"}}
	got := DescribeFailure(r, "supervisor")
	if !strings.HasPrefix(got, " (HTTP 403: Forbidden: bot was blocked by the user) — open Telegram") || !strings.Contains(got, "the supervisor bot") {
		t.Errorf("describe = %q", got)
	}
	if DescribeFailure(nil, "") != "" {
		t.Error("nil failure should describe as empty")
	}
	if got := DescribeFailure(&telegram.Response{Status: 502, Body: map[string]any{}}, ""); got != " (HTTP 502)" {
		t.Errorf("plain = %q", got)
	}
}

func TestAppendSummarySkipsWhenBodyPresent(t *testing.T) {
	doc, _ := jsonx.DecodeObject([]byte(`{"status":"working","agent_reasoning":["why"],"tasks":[],"questions_for_user":[],"next_actions":[]}`))
	state := jsonx.NewObject()
	if got := AppendSummary("  hi  ", doc, state); got != "hi\n\nAnalysis:\n- why" {
		t.Errorf("append = %q", got)
	}
	if got := AppendSummary("see analysis: below", doc, state); got != "see analysis: below" {
		t.Errorf("already has body = %q", got)
	}
	if got := Summarize(doc, state); got != "Tether Update\nStatus: working\n\nAnalysis:\n- why" {
		t.Errorf("summarize = %q", got)
	}
}
