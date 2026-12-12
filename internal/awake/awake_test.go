package awake

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseArgs(t *testing.T) {
	cfg, err := ParseArgs(nil)
	if err != nil || cfg.Interval != time.Minute || cfg.Click {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
	cfg, err = ParseArgs([]string{"click", "interval=30s"})
	if err != nil || cfg.Interval != 30*time.Second || !cfg.Click {
		t.Fatalf("click interval=30s: %+v %v", cfg, err)
	}
	for _, bad := range [][]string{{"interval=abc"}, {"interval=500ms"}, {"jump"}, {"Click"}} {
		if _, err := ParseArgs(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestRandomPointStaysInsideAndOutOfTheCorner(t *testing.T) {
	scrs := []rect{{0, 0, 1920, 1080}, {-1280, 200, 1280, 1024}, {0, 0, 40, 30}}
	for _, scr := range scrs {
		for _, pick := range []func(int) int{func(int) int { return 0 }, func(n int) int { return n - 1 }} {
			p := randomPoint(scr, pick)
			if p.X < scr.X || p.X >= scr.X+scr.W || p.Y < scr.Y || p.Y >= scr.Y+scr.H {
				t.Errorf("%v outside %v", p, scr)
			}
			if inCorner(p, scr) {
				t.Errorf("%v is in the stop corner of %v", p, scr)
			}
		}
	}
}

func TestInCorner(t *testing.T) {
	scr := rect{100, 50, 800, 600}
	cases := map[point]bool{{100, 50}: true, {104, 54}: true, {105, 50}: false, {100, 55}: false, {0, 0}: true, {500, 300}: false}
	for p, want := range cases {
		if got := inCorner(p, scr); got != want {
			t.Errorf("inCorner(%v) = %v, want %v", p, got, want)
		}
	}
}

// fake is a scriptable platform.
type fake struct {
	mu      sync.Mutex
	scr     rect
	pos     point
	stuck   bool // MoveTo does not really move
	desktop bool
	clicks  []point
	moves   int
	onMove  func(f *fake)
}

func (f *fake) PrimaryScreen() (rect, error) { return f.scr, nil }
func (f *fake) CursorPos() (point, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pos, nil
}
func (f *fake) MoveTo(p point) error {
	f.mu.Lock()
	f.moves++
	if !f.stuck {
		f.pos = p
	}
	hook := f.onMove
	f.mu.Unlock()
	if hook != nil {
		hook(f)
	}
	return nil
}
func (f *fake) Click() error {
	f.clicks = append(f.clicks, f.pos)
	return nil
}
func (f *fake) DesktopAt(point) (bool, string) {
	if f.desktop {
		return true, ""
	}
	return false, "an application window is under the point"
}
func (f *fake) KeepAwake() (func(), error) { return func() {}, nil }
func (f *fake) Close()                     {}

func testLog(buf *bytes.Buffer) logger {
	return logger{w: buf, now: func() time.Time { return time.Date(2026, 12, 12, 9, 30, 0, 0, time.UTC) }}
}

func TestStepMovesAndLogsFromTo(t *testing.T) {
	var buf bytes.Buffer
	f := &fake{scr: rect{0, 0, 1000, 800}, pos: point{7, 9}}
	step(f, Config{}, testLog(&buf))
	out := buf.String()
	if f.moves != 1 || !strings.HasPrefix(out, "2026-12-12 09:30:00 move from (7,9) to (") {
		t.Fatalf("log %q moves %d", out, f.moves)
	}
	if len(f.clicks) != 0 || strings.Contains(out, "click") {
		t.Errorf("clicked without the click argument: %q", out)
	}
}

func TestStepClicksOnlyOnDesktop(t *testing.T) {
	var buf bytes.Buffer
	f := &fake{scr: rect{0, 0, 1000, 800}, desktop: false}
	step(f, Config{Click: true}, testLog(&buf))
	if len(f.clicks) != 0 || !strings.Contains(buf.String(), "click skipped at (") {
		t.Fatalf("clicked on a window: %q", buf.String())
	}

	buf.Reset()
	f.desktop = true
	step(f, Config{Click: true}, testLog(&buf))
	if len(f.clicks) != 1 || f.clicks[0] != f.pos || !strings.Contains(buf.String(), "click at (") {
		t.Fatalf("no click on desktop: %q %v", buf.String(), f.clicks)
	}
}

func TestStepNoClickWhenPointerDidNotArrive(t *testing.T) {
	var buf bytes.Buffer
	f := &fake{scr: rect{0, 0, 1000, 800}, desktop: true, stuck: true, pos: point{300, 300}}
	step(f, Config{Click: true}, testLog(&buf))
	if len(f.clicks) != 0 || !strings.Contains(buf.String(), "but the pointer is at (300,300)") {
		t.Fatalf("clicked although the move failed: %q", buf.String())
	}
}

func TestLoopStopsAtTopLeftCorner(t *testing.T) {
	var buf bytes.Buffer
	f := &fake{scr: rect{0, 0, 1000, 800}, pos: point{400, 400}}
	go func() {
		time.Sleep(3 * watchEvery)
		f.mu.Lock()
		f.pos = point{0, 0}
		f.mu.Unlock()
	}()
	done := make(chan string, 1)
	go func() { done <- loop(context.Background(), f, Config{Interval: time.Hour}, testLog(&buf)) }()
	select {
	case why := <-done:
		if !strings.Contains(why, "top left corner (0,0)") {
			t.Fatalf("reason %q", why)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("did not stop at the corner")
	}
}

func TestLoopIgnoresCornerUntilPointerLeftIt(t *testing.T) {
	var buf bytes.Buffer
	f := &fake{scr: rect{0, 0, 1000, 800}, pos: point{0, 0}}
	ctx, cancel := context.WithTimeout(context.Background(), 4*watchEvery)
	defer cancel()
	if why := loop(ctx, f, Config{Interval: time.Hour}, testLog(&buf)); !strings.Contains(why, "Ctrl+C") {
		t.Fatalf("stopped at start-up corner: %q", why)
	}
}

func TestLoopMovesEveryInterval(t *testing.T) {
	var buf bytes.Buffer
	f := &fake{scr: rect{0, 0, 1000, 800}, pos: point{400, 400}}
	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	loop(ctx, f, Config{Interval: 100 * time.Millisecond}, testLog(&buf))
	if f.moves < 2 {
		t.Fatalf("moves = %d, want >= 2", f.moves)
	}
}
