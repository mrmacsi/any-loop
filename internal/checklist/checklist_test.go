package checklist

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/telegram"
)

func TestRenderLine(t *testing.T) {
	cases := []struct{ desc, status, result, want string }{
		{" Fix it ", "pending", "", "⬜ Fix it"},
		{"Fix it", "working", "", "⬜ Fix it (working)"},
		{"Fix it", "completed", " done ", "✅ Fix it\n\nResult: done"},
		{"Fix it", "completed", "", "✅ Fix it"},
	}
	for _, c := range cases {
		if got := RenderLine(c.desc, c.status, c.result); got != c.want {
			t.Errorf("RenderLine(%q,%q,%q) = %q", c.desc, c.status, c.result, got)
		}
	}
	long := RenderLine(strings.Repeat("é", 5000), "pending", "")
	if r := []rune(long); len(r) != 4000 || !strings.HasSuffix(long, "...") {
		t.Errorf("clamp: %d runes", len(r))
	}
}

type fakeAPI struct {
	mu    sync.Mutex
	calls []string
	edits int // editMessageText responses fail when > 0 remaining
}

func (f *fakeAPI) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r.ParseForm()
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	f.calls = append(f.calls, method+":"+r.Form.Get("text"))
	if method == "editMessageText" && f.edits > 0 {
		f.edits--
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"ok":false}`))
		return
	}
	w.Write([]byte(`{"ok":true,"result":{"message_id":77}}`))
}

func TestApplySendsThenEditsAndDedups(t *testing.T) {
	api := &fakeAPI{}
	srv := httptest.NewServer(http.HandlerFunc(api.handler))
	defer srv.Close()
	client := telegram.Client{Token: "t", BaseURL: srv.URL}
	state := filepath.Join(t.TempDir(), "checklist_state.json")
	ctx := context.Background()

	Apply(ctx, client, "42", state, []Event{{ID: "t-1", Description: "Task one", Status: "pending"}})
	Apply(ctx, client, "42", state, []Event{{ID: "t-1", Description: "Task one", Status: "pending"}}) // unchanged
	Apply(ctx, client, "42", state, []Event{{ID: "t-1", Status: "working"}})                          // description from state
	api.edits = 1
	Apply(ctx, client, "42", state, []Event{{ID: "t-1", Status: "completed", Result: "ok"}}) // edit fails -> resend

	want := []string{
		"sendMessage:⬜ Task one",
		"editMessageText:⬜ Task one (working)",
		"editMessageText:✅ Task one\n\nResult: ok",
		"sendMessage:✅ Task one\n\nResult: ok",
	}
	if strings.Join(api.calls, "|") != strings.Join(want, "|") {
		t.Errorf("calls =\n%q\nwant\n%q", api.calls, want)
	}

	raw, _ := os.ReadFile(state)
	doc, err := jsonx.DecodeObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	task := doc.Object("tasks").Object("t-1")
	if doc.String("chat_id") != "42" || task.String("status") != "completed" || scalar(task, "message_id") != "77" {
		t.Errorf("state = %s", raw)
	}

	// A different chat forgets old message ids and sends fresh.
	Apply(ctx, client, "99", state, []Event{{ID: "t-1", Description: "Task one", Status: "completed", Result: "ok"}})
	if last := api.calls[len(api.calls)-1]; !strings.HasPrefix(last, "sendMessage:") {
		t.Errorf("new chat should send, got %q", last)
	}
}

func TestApplyDisabledWritesNothingRemote(t *testing.T) {
	state := filepath.Join(t.TempDir(), "s.json")
	Apply(context.Background(), telegram.Client{Disabled: true}, "1", state, []Event{{ID: "t-1", Description: "x", Status: "pending"}})
	raw, _ := os.ReadFile(state)
	doc, _ := jsonx.DecodeObject(raw)
	if doc == nil || doc.Object("tasks").Len() != 0 {
		t.Errorf("disabled send must not track a message: %s", raw)
	}
}
