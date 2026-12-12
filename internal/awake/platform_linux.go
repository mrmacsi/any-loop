//go:build linux

package awake

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

type linux struct {
	x *xconn
}

func newPlatform() (platform, error) {
	if strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") {
		return nil, errors.New("this is a Wayland session; awake supports X11 only (log in with an \"on Xorg\" session)")
	}
	x, err := openX()
	if err != nil {
		return nil, err
	}
	return &linux{x: x}, nil
}

// PrimaryScreen is the RandR primary monitor, or the whole X screen when
// RandR has no primary set.
func (l *linux) PrimaryScreen() (rect, error) {
	if r, ok := l.x.primaryCRTC(); ok {
		return r, nil
	}
	return rect{0, 0, l.x.width, l.x.height}, nil
}

func (l *linux) CursorPos() (point, error) {
	p, _, err := l.x.queryPointer()
	return p, err
}

// MoveTo uses XTEST, which the server treats as real input (resets idle and
// screen-saver timers). Without XTEST it warps the pointer instead.
func (l *linux) MoveTo(p point) error {
	if op := l.x.extension("XTEST"); op != 0 {
		return l.x.fakeInput(op, 6, 0, p)
	}
	return l.x.warpPointer(p)
}

func (l *linux) Click() error {
	op := l.x.extension("XTEST")
	if op == 0 {
		return errors.New("the X server has no XTEST extension")
	}
	if err := l.x.fakeInput(op, 4, 1, point{}); err != nil {
		return err
	}
	return l.x.fakeInput(op, 5, 1, point{})
}

// DesktopAt says yes when the pointer is over the bare root window, or over a
// window the window manager marks as the desktop (_NET_WM_WINDOW_TYPE_DESKTOP).
// Docks/panels, menus, apps and anything unidentified are a no.
func (l *linux) DesktopAt(p point) (bool, string) {
	pos, child, err := l.x.queryPointer()
	if err != nil {
		return false, "could not query the pointer: " + err.Error()
	}
	if pos != p {
		return false, "pointer is not at the target"
	}
	if child == 0 {
		return true, ""
	}
	wmState, err1 := l.x.internAtom("WM_STATE")
	typeAtom, err2 := l.x.internAtom("_NET_WM_WINDOW_TYPE")
	desktop, err3 := l.x.internAtom("_NET_WM_WINDOW_TYPE_DESKTOP")
	if err1 != nil || err2 != nil || err3 != nil || wmState == 0 || typeAtom == 0 || desktop == 0 {
		return false, "a window is under the point and its type is unknown"
	}
	client := l.findClient(child, wmState, 3)
	if client == 0 {
		return false, "a window without a known type (menu, panel or overlay) is under the point"
	}
	val, err := l.x.property(client, typeAtom)
	if err != nil {
		return false, "could not read the window type: " + err.Error()
	}
	for i := 0; i+4 <= len(val); i += 4 {
		if le.Uint32(val[i:]) == desktop {
			return true, ""
		}
	}
	return false, fmt.Sprintf("an application window or panel (0x%x) is under the point", client)
}

// findClient returns w or the first descendant (window managers wrap client
// windows in frames) that has WM_STATE, searching depth levels down.
func (l *linux) findClient(w, wmState uint32, depth int) uint32 {
	if v, err := l.x.property(w, wmState); err == nil && v != nil {
		return w
	}
	if depth == 0 {
		return 0
	}
	kids, err := l.x.queryTree(w)
	if err != nil {
		return 0
	}
	for i := len(kids) - 1; i >= 0; i-- { // topmost first
		if c := l.findClient(kids[i], wmState, depth-1); c != 0 {
			return c
		}
	}
	return 0
}

// KeepAwake resets the X screen saver / DPMS timers every 30 s and, where
// systemd is present, holds a logind inhibitor against idle and sleep.
func (l *linux) KeepAwake() (func(), error) {
	if err := l.x.resetScreenSaver(); err != nil {
		return nil, fmt.Errorf("X screen saver reset: %w", err)
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				l.x.resetScreenSaver()
			}
		}
	}()

	var inhibit *exec.Cmd
	if path, err := exec.LookPath("systemd-inhibit"); err == nil {
		inhibit = exec.Command(path, "--what=idle:sleep", "--who=awake",
			"--why=keeping the computer from going idle", "--mode=block", "sleep", "infinity")
		if inhibit.Start() != nil {
			inhibit = nil
		}
	}
	return func() {
		close(stop)
		<-done
		if inhibit != nil && inhibit.Process != nil {
			inhibit.Process.Kill()
			inhibit.Wait()
		}
	}, nil
}

func (l *linux) Close() { l.x.c.Close() }
