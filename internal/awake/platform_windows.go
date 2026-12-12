//go:build windows

package awake

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	procSetProcessDPIAware      = user32.NewProc("SetProcessDPIAware")
	procGetSystemMetrics        = user32.NewProc("GetSystemMetrics")
	procGetCursorPos            = user32.NewProc("GetCursorPos")
	procSetCursorPos            = user32.NewProc("SetCursorPos")
	procSendInput               = user32.NewProc("SendInput")
	procWindowFromPoint         = user32.NewProc("WindowFromPoint")
	procGetAncestor             = user32.NewProc("GetAncestor")
	procGetClassNameW           = user32.NewProc("GetClassNameW")
	procSetThreadExecutionState = kernel32.NewProc("SetThreadExecutionState")
	procCoInitializeEx          = ole32.NewProc("CoInitializeEx")
	procCoUninitialize          = ole32.NewProc("CoUninitialize")
	procCoCreateInstance        = ole32.NewProc("CoCreateInstance")
)

const (
	smCxScreen = 0
	smCyScreen = 1

	inputMouse          = 0
	mouseeventfMove     = 0x0001
	mouseeventfLeftDown = 0x0002
	mouseeventfLeftUp   = 0x0004
	mouseeventfAbsolute = 0x8000

	gaRoot = 2

	esContinuous      = 0x80000000
	esSystemRequired  = 0x00000001
	esDisplayRequired = 0x00000002

	coinitApartmentThreaded = 0x2
	clsctxInprocServer      = 0x1

	// UI Automation control types.
	uiaListControlTypeID = 50008
	uiaPaneControlTypeID = 50033

	// vtable slots (IUnknown takes 0-2).
	vtRelease               = 2
	vtElementFromPoint      = 7  // IUIAutomation::ElementFromPoint
	vtGetCurrentControlType = 21 // IUIAutomationElement::get_CurrentControlType
)

// CLSID_CUIAutomation and IID_IUIAutomation.
var (
	clsidCUIAutomation = syscall.GUID{Data1: 0xff48dba4, Data2: 0x60ef, Data3: 0x4201, Data4: [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidIUIAutomation   = syscall.GUID{Data1: 0x30cbe57d, Data2: 0xd9d0, Data3: 0x452a, Data4: [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}
)

type winPoint struct{ X, Y int32 }

type mouseInput struct {
	Dx, Dy    int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

// input is the Win32 INPUT struct for a mouse event (40 bytes on 64-bit).
type input struct {
	Type uint32
	Mi   mouseInput
}

type windows struct {
	stop chan struct{}
}

func newPlatform() (platform, error) {
	// Real pixels on scaled displays, so positions and sizes agree.
	procSetProcessDPIAware.Call()
	return &windows{}, nil
}

func (w *windows) PrimaryScreen() (rect, error) {
	cx, _, _ := procGetSystemMetrics.Call(smCxScreen)
	cy, _, _ := procGetSystemMetrics.Call(smCyScreen)
	if cx == 0 || cy == 0 {
		return rect{}, errors.New("GetSystemMetrics returned 0")
	}
	return rect{0, 0, int(cx), int(cy)}, nil
}

func (w *windows) CursorPos() (point, error) {
	var p winPoint
	if r, _, err := procGetCursorPos.Call(uintptr(unsafe.Pointer(&p))); r == 0 {
		return point{}, fmt.Errorf("GetCursorPos: %v", err)
	}
	return point{int(p.X), int(p.Y)}, nil
}

// MoveTo sends a real input event, which resets the idle timer (a bare
// SetCursorPos does not). Falls back to SetCursorPos if SendInput is blocked.
func (w *windows) MoveTo(p point) error {
	scr, err := w.PrimaryScreen()
	if err != nil {
		return err
	}
	in := input{Type: inputMouse, Mi: mouseInput{
		Dx:    int32(normalize(p.X, scr.W)),
		Dy:    int32(normalize(p.Y, scr.H)),
		Flags: mouseeventfMove | mouseeventfAbsolute,
	}}
	if sendInputs(in) == nil {
		// Absolute coordinates are rounded to 1/65535 of the screen; land
		// exactly on the target.
		procSetCursorPos.Call(uintptr(p.X), uintptr(p.Y))
		return nil
	}
	if r, _, err := procSetCursorPos.Call(uintptr(p.X), uintptr(p.Y)); r == 0 {
		return fmt.Errorf("SendInput and SetCursorPos failed: %v", err)
	}
	return nil
}

// normalize maps a pixel to SendInput's absolute 0..65535 range.
func normalize(v, size int) int {
	if size <= 1 {
		return 0
	}
	return (v*65535 + (size-1)/2) / (size - 1)
}

func (w *windows) Click() error {
	down := input{Type: inputMouse, Mi: mouseInput{Flags: mouseeventfLeftDown}}
	up := input{Type: inputMouse, Mi: mouseInput{Flags: mouseeventfLeftUp}}
	return sendInputs(down, up)
}

func sendInputs(in ...input) error {
	n, _, err := procSendInput.Call(uintptr(len(in)), uintptr(unsafe.Pointer(&in[0])), unsafe.Sizeof(in[0]))
	if int(n) != len(in) {
		return fmt.Errorf("SendInput sent %d of %d events (blocked by a higher-privilege window or UIPI?): %v", n, len(in), err)
	}
	return nil
}

// DesktopAt says yes only when the top-level window under p is the desktop
// (Progman/WorkerW) and UI Automation reports the desktop list or pane there,
// not an icon.
func (w *windows) DesktopAt(p point) (bool, string) {
	hwnd, _, _ := procWindowFromPoint.Call(uintptr(uint32(int32(p.X))) | uintptr(uint32(int32(p.Y)))<<32)
	if hwnd == 0 {
		return false, "no window found under the point"
	}
	root, _, _ := procGetAncestor.Call(hwnd, gaRoot)
	if root == 0 {
		return false, "could not find the top-level window"
	}
	class := className(root)
	if class != "Progman" && class != "WorkerW" {
		return false, "window under the point (" + class + ") is not the desktop"
	}
	ct, err := uiaControlTypeAt(p)
	if err != nil {
		return false, "could not check for a desktop icon: " + err.Error()
	}
	if ct != uiaListControlTypeID && ct != uiaPaneControlTypeID {
		return false, fmt.Sprintf("a desktop icon or other item is under the point (UI Automation control type %d)", ct)
	}
	return true, ""
}

func className(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

// uiaControlTypeAt asks UI Automation which element is at p and returns its
// control type (e.g. List for empty desktop, ListItem for an icon).
func uiaControlTypeAt(p point) (int32, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded); int32(hr) < 0 {
		return 0, fmt.Errorf("CoInitializeEx: 0x%08x", uint32(hr))
	}
	defer procCoUninitialize.Call()

	var auto *comObject
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidCUIAutomation)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIUIAutomation)), uintptr(unsafe.Pointer(&auto)))
	if int32(hr) < 0 || auto == nil {
		return 0, fmt.Errorf("CoCreateInstance(CUIAutomation): 0x%08x", uint32(hr))
	}
	defer comCall(auto, vtRelease)

	var elem *comObject
	pt := uintptr(uint32(int32(p.X))) | uintptr(uint32(int32(p.Y)))<<32
	if hr := comCall(auto, vtElementFromPoint, pt, uintptr(unsafe.Pointer(&elem))); int32(hr) < 0 || elem == nil {
		return 0, fmt.Errorf("ElementFromPoint: 0x%08x", uint32(hr))
	}
	defer comCall(elem, vtRelease)

	var ct int32
	if hr := comCall(elem, vtGetCurrentControlType, uintptr(unsafe.Pointer(&ct))); int32(hr) < 0 {
		return 0, fmt.Errorf("get_CurrentControlType: 0x%08x", uint32(hr))
	}
	return ct, nil
}

// comObject is a COM interface pointer: its first field is the vtable.
type comObject struct {
	vtbl *[32]uintptr
}

// comCall calls method slot of a COM object's vtable.
func comCall(obj *comObject, slot int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(obj.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(obj))}, args...)...)
	return r
}

// KeepAwake holds ES_CONTINUOUS|ES_SYSTEM_REQUIRED|ES_DISPLAY_REQUIRED on one
// locked thread; the setting belongs to that thread, so it must stay alive.
func (w *windows) KeepAwake() (func(), error) {
	w.stop = make(chan struct{})
	errc := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if r, _, err := procSetThreadExecutionState.Call(esContinuous | esSystemRequired | esDisplayRequired); r == 0 {
			errc <- fmt.Errorf("SetThreadExecutionState: %v", err)
			return
		}
		errc <- nil
		<-w.stop
		procSetThreadExecutionState.Call(esContinuous)
	}()
	if err := <-errc; err != nil {
		return nil, err
	}
	return func() { close(w.stop); <-done }, nil
}

func (w *windows) Close() {}
