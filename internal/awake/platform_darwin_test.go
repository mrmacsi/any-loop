//go:build darwin && cgo

package awake

import (
	"os"
	"testing"
)

// Read-only checks against the real Mac (no moves, no clicks). Run with
// AWAKE_REAL=1 go test -run Real ./internal/awake
func TestRealReadOnly(t *testing.T) {
	if os.Getenv("AWAKE_REAL") != "1" {
		t.Skip("set AWAKE_REAL=1 to check against this Mac")
	}
	p, err := newPlatform()
	if err != nil {
		t.Fatal(err)
	}
	scr, err := p.PrimaryScreen()
	if err != nil || scr.W <= 0 || scr.H <= 0 {
		t.Fatalf("screen %+v %v", scr, err)
	}
	pos, err := p.CursorPos()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("screen %+v, cursor %+v", scr, pos)
	menuBar := point{scr.X + scr.W/2, scr.Y + 5}
	if ok, why := p.DesktopAt(menuBar); ok {
		t.Errorf("menu bar %v reported as empty desktop", menuBar)
	} else {
		t.Logf("menu bar %v: %s", menuBar, why)
	}
	for _, q := range []point{{scr.W / 2, scr.H / 2}, {scr.W / 4, scr.H / 3}, {scr.W - 100, scr.H / 2}} {
		ok, why := p.DesktopAt(q)
		t.Logf("%v empty desktop=%v %s", q, ok, why)
	}
	release, err := p.KeepAwake()
	if err != nil {
		t.Fatal(err)
	}
	release()
}
