package channel

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mrmacsi/any-loop/internal/jsonx"
)

func newStore(t *testing.T) Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tether.json")
	if created, err := Ensure(path); err != nil || !created {
		t.Fatalf("Ensure = %v, %v", created, err)
	}
	return Store{Path: path}
}

func fixedClock(t *testing.T, ts string) {
	t.Helper()
	at, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		t.Fatal(err)
	}
	old := Now
	Now = func() time.Time { return at }
	t.Cleanup(func() { Now = old })
}

func TestEnsureAndInitial(t *testing.T) {
	s := newStore(t)
	if created, err := Ensure(s.Path); err != nil || created {
		t.Errorf("second Ensure should not create: %v %v", created, err)
	}
	doc, err := s.Read()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(doc.Keys(), ","); got != "status,agent_reasoning,questions_for_user,next_actions,dry_run,user_communications,tasks,agents" {
		t.Errorf("initial keys = %s", got)
	}
	if doc.String("status") != "idle" {
		t.Errorf("status = %q", doc.String("status"))
	}
}

func TestReadAndMutateErrors(t *testing.T) {
	missing := Store{Path: filepath.Join(t.TempDir(), "nope.json")}
	if _, err := missing.Read(); err != ErrUnreadable {
		t.Errorf("Read missing = %v", err)
	}
	if err := missing.Mutate(func(*jsonx.Object) error { return nil }); err != ErrUnreadable {
		t.Errorf("Mutate missing = %v", err)
	}

	bad := Store{Path: filepath.Join(t.TempDir(), "bad.json")}
	os.WriteFile(bad.Path, []byte("not json"), 0o644)
	if err := bad.Mutate(func(*jsonx.Object) error { return nil }); err != ErrUnreadable {
		t.Errorf("Mutate unparseable = %v", err)
	}
	if raw, _ := os.ReadFile(bad.Path); string(raw) != "not json" {
		t.Error("a failed mutate must not touch the file")
	}
}

func TestMutateKeepsUnknownFieldsInOrder(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "tether.json")}
	os.WriteFile(s.Path, []byte(`{"custom":{"x":1},"status":"idle","zzz":[1,2]}`), 0o644)
	if err := s.Mutate(func(d *jsonx.Object) error { d.Set("status", "working"); return nil }); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(s.Path)
	want := "{\n    \"custom\": {\n        \"x\": 1\n    },\n    \"status\": \"working\",\n    \"zzz\": [\n        1,\n        2\n    ]\n}\n"
	if string(raw) != want {
		t.Errorf("file = %q", raw)
	}
}

func TestConcurrentMutatesDoNotLoseWrites(t *testing.T) {
	s := newStore(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := s.AppendMessage(time.Now().Format("150405.000000000")+string(rune('a'+i)), "msg "+string(rune('a'+i)), "", "human"); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	doc, _ := s.Read()
	if n := len(doc.Array("user_communications")); n != 20 {
		t.Errorf("messages = %d, want 20 (a write was lost)", n)
	}
}

func TestAppendDedupAndCap(t *testing.T) {
	fixedClock(t, "2026-12-12T00:00:00Z")
	s := newStore(t)
	s.AppendMessage("1", "hello", "", "human")
	s.AppendMessage("1", "hello again", "", "human") // same id
	s.AppendMessage("2", "hello", "", "human")       // same text as last
	s.AppendMessage("3", "with image", "tether/inbox/3.jpg", "robot")
	doc, _ := s.Read()
	msgs := NormalizeMessages(mustGet(doc, "user_communications"))
	if len(msgs) != 2 {
		t.Fatalf("messages = %d, want 2", len(msgs))
	}
	last := msgs[1]
	if last.String("image") != "tether/inbox/3.jpg" || last.String("author") != "human" || last.String("received_at") != "2026-12-12T00:00:00+00:00" {
		t.Errorf("last message = %v", last.Keys())
	}

	for i := 0; i < MaxMessages+5; i++ {
		s.AppendMessage("bulk"+string(rune('A'+i)), "m"+string(rune('A'+i)), "", "human")
	}
	doc, _ = s.Read()
	if n := len(doc.Array("user_communications")); n != MaxMessages {
		t.Errorf("cap: %d messages, want %d", n, MaxMessages)
	}
}

func TestMarkReadAndPrune(t *testing.T) {
	fixedClock(t, "2026-12-12T00:00:00Z")
	s := newStore(t)
	for _, id := range []string{"a", "b", "c"} {
		s.AppendMessage(id, "text "+id, "", "human")
	}
	if err := s.MarkRead([]string{"a"}); err != nil {
		t.Fatal(err)
	}
	doc, _ := s.Read()
	if u := Unread(doc); len(u) != 2 || u[0].String("id") != "b" {
		t.Errorf("unread after marking a = %d", len(u))
	}
	s.MarkRead(nil)
	doc, _ = s.Read()
	if len(Unread(doc)) != 0 {
		t.Error("MarkRead(nil) should mark everything read")
	}

	s.AppendMessage("close", "@close!", "", "human")
	s.MarkRead(nil)
	fixedClock(t, "2026-12-12T00:05:00Z")
	if err := s.PruneRead(60 * time.Second); err != nil {
		t.Fatal(err)
	}
	doc, _ = s.Read()
	msgs := NormalizeMessages(mustGet(doc, "user_communications"))
	if len(msgs) != 1 || msgs[0].String("id") != "close" {
		t.Errorf("after prune: %d messages, want only the unconsumed close request", len(msgs))
	}

	s.Mutate(func(d *jsonx.Object) error {
		d.Set("close_request", jsonx.NewObject().Set("message_id", "close").Set("closed_at", "2026-12-12T00:04:00+00:00"))
		return nil
	})
	s.PruneRead(-time.Second)
	doc, _ = s.Read()
	if n := len(doc.Array("user_communications")); n != 0 {
		t.Errorf("an honored close request should age out, %d left", n)
	}
}

func TestCloseCommandDetection(t *testing.T) {
	for text, want := range map[string]bool{"@close": true, " @CLOSE. ": true, "@close!?": true, "please @close": false, "@closed": false} {
		if got := IsCloseCommand(text); got != want {
			t.Errorf("IsCloseCommand(%q) = %v", text, got)
		}
	}
}

func TestNormalizeLegacyShapes(t *testing.T) {
	fixedClock(t, "2026-12-12T00:00:00Z")
	if got := NormalizeMessages("  typed by hand \n"); len(got) != 1 || got[0].String("text") != "typed by hand" || !strings.HasPrefix(got[0].String("id"), "manual-") {
		t.Errorf("string form = %v", got)
	}
	if got := NormalizeMessages("   "); got != nil {
		t.Error("blank string should give no messages")
	}
	v, _ := jsonx.Decode([]byte(`[{"text":"x","read":1,"id":7},{"no":"text"},"junk",{"text":"y","author":"coach"}]`))
	got := NormalizeMessages(v)
	if len(got) != 2 || got[0].String("id") != "7" || !got[0].Bool("read") || got[1].String("author") != "human" {
		t.Errorf("list form = %d messages", len(got))
	}
}
