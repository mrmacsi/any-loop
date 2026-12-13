package notifier

import (
	"strings"
	"testing"

	"context"
	"encoding/json"
	"fmt"
	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/telegram"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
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

func TestParseButton(t *testing.T) {
	cases := []struct {
		in    string
		token string
		idx   int
		ok    bool
	}{
		{"ans:abc:2", "abc", 2, true},
		{"ans::2", "", 0, false},
		{"ans:abc:x", "", 0, false},
		{"ans:abc:-1", "", 0, false},
		{"other:abc:1", "", 0, false},
	}
	for _, c := range cases {
		token, idx, ok := ParseButton(c.in)
		if token != c.token || idx != c.idx || ok != c.ok {
			t.Errorf("ParseButton(%q) = %q %d %v", c.in, token, idx, ok)
		}
	}
	if QuestionText("3", "Go?") != "Q3. Go?" || QuestionText("", "Go?") != "Go?" {
		t.Error("QuestionText")
	}
}

func TestSendQuestionButtons(t *testing.T) {
	var forms []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		forms = append(forms, r.Form)
		fmt.Fprint(w, `{"ok":true,"result":{"message_id":77}}`)
	}))
	defer srv.Close()
	doc := jsonx.NewObject().Set("questions_for_user", []any{
		jsonx.NewObject().Set("id", "q1").Set("question", "Left or right?").Set("asked_at", "T").Set("options", []any{"a) left", "b) right"}),
		jsonx.NewObject().Set("id", "q2").Set("question", "Open text").Set("asked_at", "T"),
	})
	statePath := filepath.Join(t.TempDir(), "poll_state.json")
	s := Sender{Client: telegram.Client{Token: "T", BaseURL: srv.URL}, ChatID: "42", Buttons: true}
	if sent := s.SendQuestionPolls(context.Background(), doc, statePath); len(sent) != 1 || sent[0] != "q1" {
		t.Fatalf("sent = %v", sent)
	}
	if len(forms) != 2 { // the question with buttons, then the "tap a button" hint
		t.Fatalf("%d calls", len(forms))
	}
	if forms[0].Get("text") != "Qq1. Left or right?" || !strings.Contains(forms[1].Get("text"), "tap a button") {
		t.Errorf("texts = %q / %q", forms[0].Get("text"), forms[1].Get("text"))
	}
	var markup struct {
		InlineKeyboard [][]struct {
			Text         string `json:"text"`
			CallbackData string `json:"callback_data"`
		} `json:"inline_keyboard"`
	}
	if err := json.Unmarshal([]byte(forms[0].Get("reply_markup")), &markup); err != nil || len(markup.InlineKeyboard) != 2 {
		t.Fatalf("reply_markup = %s (%v)", forms[0].Get("reply_markup"), err)
	}
	b := markup.InlineKeyboard[1][0]
	token, idx, ok := ParseButton(b.CallbackData)
	if b.Text != "b) right" || !ok || idx != 1 || len(b.CallbackData) > 64 {
		t.Errorf("button = %+v", b)
	}
	meta := LoadPollState(statePath).Object(ButtonStateID(token))
	if meta == nil || meta.String("text") != "Qq1. Left or right?" || meta.String("dedup") != "q:q1@T" {
		t.Fatalf("poll_state entry = %v", meta)
	}
	// Sending again does not repeat the question.
	forms = nil
	if sent := s.SendQuestionPolls(context.Background(), doc, statePath); len(sent) != 0 || len(forms) != 0 {
		t.Errorf("resent: %v, %d calls", sent, len(forms))
	}
}
