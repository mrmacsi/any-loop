//go:build darwin && cgo

package awake

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework CoreGraphics -framework CoreFoundation -framework IOKit -framework ApplicationServices -framework AppKit
#import <AppKit/AppKit.h>
#include <ApplicationServices/ApplicationServices.h>
#include <CoreGraphics/CoreGraphics.h>
#include <IOKit/pwr_mgt/IOPMLib.h>

static void mainDisplay(double *x, double *y, double *w, double *h) {
	CGRect r = CGDisplayBounds(CGMainDisplayID());
	*x = r.origin.x; *y = r.origin.y; *w = r.size.width; *h = r.size.height;
}

static int cursor(double *x, double *y) {
	CGEventRef e = CGEventCreate(NULL);
	if (!e) return -1;
	CGPoint p = CGEventGetLocation(e);
	CFRelease(e);
	*x = p.x; *y = p.y;
	return 0;
}

static int postMouse(CGEventType type, double x, double y) {
	CGEventRef e = CGEventCreateMouseEvent(NULL, type, CGPointMake(x, y), kCGMouseButtonLeft);
	if (!e) return -1;
	CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
	return 0;
}

static int warp(double x, double y) {
	if (CGWarpMouseCursorPosition(CGPointMake(x, y)) != kCGErrorSuccess) return -1;
	CGAssociateMouseAndMouseCursorPosition(true);
	return 0;
}

static int trusted(void) { return AXIsProcessTrusted() ? 1 : 0; }

// visibleArea is the primary screen minus the menu bar and the Dock, in
// top-left-origin global coordinates. Returns -1 if there is no screen.
static int visibleArea(double *x, double *y, double *w, double *h) {
	@autoreleasepool {
		NSArray<NSScreen *> *screens = [NSScreen screens];
		if (screens.count == 0) return -1;
		NSScreen *primary = screens[0];
		NSRect f = primary.frame, v = primary.visibleFrame;
		*x = v.origin.x;
		*y = f.size.height - (v.origin.y + v.size.height);
		*w = v.size.width; *h = v.size.height;
		return 0;
	}
}

// windowAt: 1 = some window (app, menu bar item, widget, ...) covers the
// point, 0 = nothing but the desktop, -1 = could not tell. The Dock's
// full-screen layer is skipped: it is there all the time and lets clicks
// through; the Dock bar itself is ruled out by visibleArea.
static int windowAt(double x, double y) {
	CGRect display = CGDisplayBounds(CGMainDisplayID());
	CFArrayRef list = CGWindowListCopyWindowInfo(
		kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	if (!list) return -1;
	int hit = 0;
	CGPoint pt = CGPointMake(x, y);
	for (CFIndex i = 0; i < CFArrayGetCount(list); i++) {
		CFDictionaryRef w = (CFDictionaryRef)CFArrayGetValueAtIndex(list, i);
		CFDictionaryRef b = (CFDictionaryRef)CFDictionaryGetValue(w, kCGWindowBounds);
		CGRect r;
		if (!b || !CGRectMakeWithDictionaryRepresentation(b, &r)) { hit = -1; break; }
		int layer = 0;
		CFNumberRef l = (CFNumberRef)CFDictionaryGetValue(w, kCGWindowLayer);
		if (l) CFNumberGetValue(l, kCFNumberIntType, &layer);
		if (layer == kCGDockWindowLevel && CGRectContainsRect(r, display)) continue;
		if (CGRectContainsPoint(r, pt)) { hit = 1; break; }
	}
	CFRelease(list);
	return hit;
}

static int assertionCreate(int display, unsigned int *id) {
	CFStringRef type = display ? kIOPMAssertionTypePreventUserIdleDisplaySleep
	                           : kIOPMAssertionTypePreventUserIdleSystemSleep;
	IOPMAssertionID a;
	IOReturn r = IOPMAssertionCreateWithName(type, kIOPMAssertionLevelOn,
		CFSTR("awake: keeping the computer from going idle"), &a);
	if (r != kIOReturnSuccess) return (int)r;
	*id = a;
	return 0;
}

static void assertionRelease(unsigned int id) { IOPMAssertionRelease(id); }
*/
import "C"

import (
	"errors"
	"fmt"
	"math"
)

type darwin struct{}

func newPlatform() (platform, error) { return darwin{}, nil }

// Coordinates are global display points with (0,0) at the top left of the
// main display, the same space CGEvent uses.
func (darwin) PrimaryScreen() (rect, error) {
	var x, y, w, h C.double
	C.mainDisplay(&x, &y, &w, &h)
	if w <= 0 || h <= 0 {
		return rect{}, errors.New("no main display")
	}
	return rect{int(x), int(y), int(w), int(h)}, nil
}

func (darwin) CursorPos() (point, error) {
	var x, y C.double
	if C.cursor(&x, &y) != 0 {
		return point{}, errors.New("cannot read the cursor position")
	}
	return point{int(math.Floor(float64(x))), int(math.Floor(float64(y)))}, nil
}

// MoveTo posts a real mouse-moved event, which counts as user activity. That
// needs the Accessibility permission; without it macOS drops the event, so
// the cursor is warped instead (moves it, but is not seen as activity).
func (d darwin) MoveTo(p point) error {
	x, y := C.double(p.X), C.double(p.Y)
	if C.trusted() == 1 && C.postMouse(C.kCGEventMouseMoved, x, y) == 0 {
		if now, err := d.CursorPos(); err == nil && now == p {
			return nil
		}
	}
	if C.warp(x, y) != 0 {
		return errors.New("CGWarpMouseCursorPosition failed")
	}
	return nil
}

func (d darwin) Click() error {
	if C.trusted() != 1 {
		return errors.New("no Accessibility permission (System Settings > Privacy & Security > Accessibility)")
	}
	p, err := d.CursorPos()
	if err != nil {
		return err
	}
	x, y := C.double(p.X), C.double(p.Y)
	if C.postMouse(C.kCGEventLeftMouseDown, x, y) != 0 || C.postMouse(C.kCGEventLeftMouseUp, x, y) != 0 {
		return errors.New("could not create the click event")
	}
	return nil
}

// DesktopAt says yes only when p is inside the screen's visible area (not the
// menu bar or Dock) and no on-screen window (apps, menu bar items, desktop
// widgets, overlays) covers it. Desktop icons are not windows, see README.
func (darwin) DesktopAt(p point) (bool, string) {
	if C.trusted() != 1 {
		return false, "no Accessibility permission, so clicks are off"
	}
	var vx, vy, vw, vh C.double
	if C.visibleArea(&vx, &vy, &vw, &vh) != 0 {
		return false, "could not read the screen layout"
	}
	visible := rect{int(math.Ceil(float64(vx))), int(math.Ceil(float64(vy))), int(vw), int(vh)}
	if !(p.X >= visible.X && p.X < visible.X+visible.W && p.Y >= visible.Y && p.Y < visible.Y+visible.H) {
		return false, "the menu bar or the Dock is under the point"
	}
	switch C.windowAt(C.double(p.X)+0.5, C.double(p.Y)+0.5) {
	case 0:
		return true, ""
	case 1:
		return false, "a window, widget or menu bar item is under the point"
	default:
		return false, "could not read the window list"
	}
}

var assertions []C.uint

func (darwin) KeepAwake() (func(), error) {
	for _, display := range []C.int{1, 0} {
		var id C.uint
		if r := C.assertionCreate(display, &id); r != 0 {
			releaseAssertions()
			return nil, fmt.Errorf("IOPMAssertionCreateWithName: 0x%x", uint32(r))
		}
		assertions = append(assertions, id)
	}
	return releaseAssertions, nil
}

func releaseAssertions() {
	for _, id := range assertions {
		C.assertionRelease(id)
	}
	assertions = nil
}

func (darwin) Close() {}
