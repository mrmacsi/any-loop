// Package awake keeps a computer from going idle: it moves the mouse to a
// random spot on the primary screen at a fixed interval, asks the OS not to
// sleep, and can click on empty desktop. Used by tools/awake (standalone) and
// by tether (awake:run). See tools/awake/README.md.
package awake

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"strings"
	"time"
)

type point struct{ X, Y int }

type rect struct{ X, Y, W, H int }

// platform is what each OS file provides.
type platform interface {
	// PrimaryScreen is the primary display in global cursor coordinates.
	PrimaryScreen() (rect, error)
	CursorPos() (point, error)
	MoveTo(p point) error
	// Click presses and releases the left button at the current position.
	Click() error
	// DesktopAt reports whether p is empty desktop, safe to click. When it
	// cannot tell, it says no and gives the reason.
	DesktopAt(p point) (ok bool, reason string)
	// KeepAwake stops the display and system from sleeping until release.
	KeepAwake() (release func(), err error)
	Close()
}

const (
	DefaultInterval = time.Minute
	cornerSize      = 5                      // px from the top left corner that stops the run
	watchEvery      = 200 * time.Millisecond // how often the corner is checked
	edgeMargin      = 50                     // random targets stay this far from the screen edges
)

// Config is what the user can set.
type Config struct {
	Interval time.Duration
	Click    bool
}

// Usage describes the arguments ParseArgs accepts.
const Usage = `  click               also click, but only on empty desktop
  interval=DURATION   time between moves, e.g. 30s, 2m (default 1m)`

// ParseArgs reads "click" and "interval=30s" style arguments.
func ParseArgs(args []string) (Config, error) {
	cfg := Config{Interval: DefaultInterval}
	for _, a := range args {
		switch {
		case a == "click":
			cfg.Click = true
		case strings.HasPrefix(a, "interval="):
			v := strings.TrimPrefix(a, "interval=")
			d, err := time.ParseDuration(v)
			if err != nil {
				return cfg, fmt.Errorf("bad interval %q: use a duration like 30s or 2m", v)
			}
			if d < time.Second {
				return cfg, errors.New("interval must be at least 1s")
			}
			cfg.Interval = d
		default:
			return cfg, fmt.Errorf("unknown argument %q", a)
		}
	}
	return cfg, nil
}

// logger writes timestamped lines.
type logger struct {
	w   io.Writer
	now func() time.Time
}

func (l logger) printf(format string, a ...any) {
	fmt.Fprintf(l.w, "%s %s\n", l.now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
}

// Run keeps the computer awake until ctx ends or the pointer goes to the top
// left corner, logging every move and click to out. It returns why it stopped.
func Run(ctx context.Context, cfg Config, out io.Writer) (string, error) {
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultInterval
	}
	log := logger{w: out, now: time.Now}
	p, err := newPlatform()
	if err != nil {
		return "", err
	}
	defer p.Close()

	if release, err := p.KeepAwake(); err != nil {
		log.printf("warning: could not stop sleep: %v (the mouse moves still count as activity)", err)
	} else {
		defer release()
	}

	mode := "move only"
	if cfg.Click {
		mode = "move and click on empty desktop"
	}
	log.printf("started: %s, every %s. Stop with Ctrl+C or by moving the mouse to the top left corner.", mode, cfg.Interval)
	reason := loop(ctx, p, cfg, log)
	log.printf("stopped: %s", reason)
	return reason, nil
}

func loop(ctx context.Context, p platform, cfg Config, log logger) string {
	tick := time.NewTicker(cfg.Interval)
	defer tick.Stop()
	watch := time.NewTicker(watchEvery)
	defer watch.Stop()

	// The corner only counts once the pointer has been outside it, so
	// starting with the pointer already there does not stop at once.
	armed := false
	for {
		select {
		case <-ctx.Done():
			return "Ctrl+C or stop request"
		case <-watch.C:
			scr, err1 := p.PrimaryScreen()
			pos, err2 := p.CursorPos()
			if err1 != nil || err2 != nil {
				continue
			}
			if !inCorner(pos, scr) {
				armed = true
			} else if armed {
				return fmt.Sprintf("mouse moved to the top left corner (%d,%d)", pos.X, pos.Y)
			}
		case <-tick.C:
			step(p, cfg, log)
		}
	}
}

func step(p platform, cfg Config, log logger) {
	scr, err := p.PrimaryScreen()
	if err != nil {
		log.printf("error: primary screen: %v", err)
		return
	}
	from, err := p.CursorPos()
	if err != nil {
		log.printf("error: cursor position: %v", err)
		return
	}
	to := randomPoint(scr, rand.IntN)
	if err := p.MoveTo(to); err != nil {
		log.printf("error: move from (%d,%d) to (%d,%d): %v", from.X, from.Y, to.X, to.Y, err)
		return
	}
	now, err := p.CursorPos()
	switch {
	case err != nil, now == to:
		log.printf("move from (%d,%d) to (%d,%d)", from.X, from.Y, to.X, to.Y)
	default:
		log.printf("move from (%d,%d) to (%d,%d), but the pointer is at (%d,%d)", from.X, from.Y, to.X, to.Y, now.X, now.Y)
	}
	if !cfg.Click {
		return
	}
	if err != nil || now != to {
		log.printf("click skipped at (%d,%d): pointer is not where it was moved", to.X, to.Y)
		return
	}
	if ok, reason := p.DesktopAt(to); !ok {
		log.printf("click skipped at (%d,%d): %s", to.X, to.Y, reason)
		return
	}
	if err := p.Click(); err != nil {
		log.printf("error: click at (%d,%d): %v", to.X, to.Y, err)
		return
	}
	log.printf("click at (%d,%d)", to.X, to.Y)
}

func inCorner(p point, scr rect) bool {
	return p.X-scr.X < cornerSize && p.Y-scr.Y < cornerSize
}

// randomPoint picks a point inside scr, away from the edges (and so never in
// the stop corner). intn is rand.IntN, replaceable in tests.
func randomPoint(scr rect, intn func(int) int) point {
	mx := min(edgeMargin, scr.W/4)
	my := min(edgeMargin, scr.H/4)
	return point{
		X: scr.X + mx + intn(max(1, scr.W-2*mx)),
		Y: scr.Y + my + intn(max(1, scr.H-2*my)),
	}
}
