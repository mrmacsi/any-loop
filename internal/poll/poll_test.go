package poll

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/jsonx"
)

func service(t *testing.T) Service {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tether.json")
	if _, err := channel.Ensure(path); err != nil {
		t.Fatal(err)
	}
	return Service{
		Store:       channel.Store{Path: path},
		RemindEvery: time.Hour,
		Anchor:      func() string { return "anchor" },
		WakeSlice:   10 * time.Millisecond,
		Tier1Wait:   200 * time.Millisecond,
		Tier2Wait:   200 * time.Millisecond,
	}
}

func TestRunWakesEarlyOnNewMessage(t *testing.T) {
	s := service(t)
	s.Run(1, true) // first call: self-anchor is due, returns at once

	go func() {
		time.Sleep(50 * time.Millisecond)
		s.Store.AppendMessage("m1", "hello", "", "human")
	}()
	start := time.Now()
	r := s.Run(MaxCycles, true)
	if r.Code != 0 || !r.Payload.Bool("has_unread") {
		t.Fatalf("code %d payload %v", r.Code, r.Payload.Keys())
	}
	if took := time.Since(start); took > 150*time.Millisecond {
		t.Errorf("did not wake early: %v", took)
	}
}

func TestRunIdleCapAndSelfAnchor(t *testing.T) {
	s := service(t)
	first := s.Run(3, true)
	if first.Code != 0 || !first.Payload.Bool("self_remind") || first.Payload.String("self_remind_anchor") != "anchor" {
		t.Fatalf("first run should self-anchor: %d", first.Code)
	}
	r := s.Run(2, true)
	if r.Code != 3 || !r.Payload.Bool("idle_capped") {
		t.Errorf("idle cap: code %d", r.Code)
	}
	doc, _ := s.Store.Read()
	if doc.Object("agents").Object("coder").String("last_seen") == "" {
		t.Error("heartbeat not stamped")
	}
}

func TestPendingTaskOnlyWakesWhenIdle(t *testing.T) {
	s := service(t)
	s.Once(1, MaxCycles, false) // consume the first self-anchor
	s.Store.Mutate(func(d *jsonx.Object) error {
		d.Set("tasks", []any{jsonx.NewObject().Set("id", "t-1").Set("description", "x").Set("status", "pending")})
		d.Set("status", "awaiting_user")
		return nil
	})
	if r := s.Once(1, MaxCycles, false); r.Code != 2 {
		t.Errorf("awaiting_user + pending should not wake, got %d", r.Code)
	}
	s.Store.Mutate(func(d *jsonx.Object) error { d.Set("status", "idle"); return nil })
	if r := s.Once(1, MaxCycles, false); r.Code != 0 || !r.Payload.Bool("has_pending_tasks") {
		t.Errorf("idle + pending should wake, got %d", r.Code)
	}
}

func TestPHPInt(t *testing.T) {
	for in, want := range map[string]int{"": 0, "abc": 0, "12": 12, "7x": 7, "-3": -3, "+4": 4} {
		if got := PHPInt(in); got != want {
			t.Errorf("PHPInt(%q) = %d, want %d", in, got, want)
		}
	}
}
