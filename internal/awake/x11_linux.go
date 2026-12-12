//go:build linux

package awake

// A minimal X11 client: just the requests awake needs, spoken directly over
// the X socket so no C library (libX11/libXtst) or Go package is needed.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var le = binary.LittleEndian

type xconn struct {
	mu     sync.Mutex
	c      net.Conn
	seq    uint16
	root   uint32
	width  int
	height int
	ext    map[string]byte // extension name -> major opcode (0 = absent)
}

// display is a parsed DISPLAY value such as ":0", ":1.0" or "host:0".
type display struct {
	host   string
	number int
	screen int
}

func parseDisplay(s string) (display, error) {
	i := strings.LastIndex(s, ":")
	if s == "" || i < 0 {
		return display{}, fmt.Errorf("bad DISPLAY %q", s)
	}
	d := display{host: s[:i]}
	num, scr, _ := strings.Cut(s[i+1:], ".")
	n, err := strconv.Atoi(num)
	if err != nil {
		return display{}, fmt.Errorf("bad DISPLAY %q", s)
	}
	d.number = n
	if scr != "" {
		if d.screen, err = strconv.Atoi(scr); err != nil {
			return display{}, fmt.Errorf("bad DISPLAY %q", s)
		}
	}
	return d, nil
}

func dialX(d display) (net.Conn, error) {
	if d.host == "" || d.host == "unix" {
		path := "/tmp/.X11-unix/X" + strconv.Itoa(d.number)
		if c, err := net.DialTimeout("unix", path, 5*time.Second); err == nil {
			return c, nil
		}
		// Abstract socket, used when /tmp is private (e.g. some sandboxes).
		return net.DialTimeout("unix", "@"+path, 5*time.Second)
	}
	return net.DialTimeout("tcp", net.JoinHostPort(d.host, strconv.Itoa(6000+d.number)), 5*time.Second)
}

// xauthEntry is one record of an .Xauthority file.
type xauthEntry struct {
	family uint16
	addr   string
	number string
	name   string
	data   []byte
}

func parseXauthority(b []byte) []xauthEntry {
	var out []xauthEntry
	r := bytes.NewReader(b)
	readStr := func() ([]byte, bool) {
		var n uint16
		if binary.Read(r, binary.BigEndian, &n) != nil {
			return nil, false
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, false
		}
		return buf, true
	}
	for {
		var e xauthEntry
		if binary.Read(r, binary.BigEndian, &e.family) != nil {
			return out
		}
		addr, ok1 := readStr()
		num, ok2 := readStr()
		name, ok3 := readStr()
		data, ok4 := readStr()
		if !(ok1 && ok2 && ok3 && ok4) {
			return out
		}
		e.addr, e.number, e.name, e.data = string(addr), string(num), string(name), data
		out = append(out, e)
	}
}

// pickCookie finds the MIT-MAGIC-COOKIE-1 for display number on this host.
func pickCookie(entries []xauthEntry, number int, hostname string) []byte {
	const (
		familyLocal = 256
		familyWild  = 65535
	)
	var fallback []byte
	for _, e := range entries {
		if e.name != "MIT-MAGIC-COOKIE-1" || (e.number != "" && e.number != strconv.Itoa(number)) {
			continue
		}
		if e.family == familyWild || (e.family == familyLocal && e.addr == hostname) {
			return e.data
		}
		if fallback == nil {
			fallback = e.data
		}
	}
	return fallback
}

func xauthCookie(number int) []byte {
	path := os.Getenv("XAUTHORITY")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		path = filepath.Join(home, ".Xauthority")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	host, _ := os.Hostname()
	return pickCookie(parseXauthority(b), number, host)
}

func pad4(n int) int { return (4 - n%4) % 4 }

func openX() (*xconn, error) {
	d, err := parseDisplay(os.Getenv("DISPLAY"))
	if err != nil {
		return nil, errors.New("DISPLAY is not set: awake needs an X11 session")
	}
	c, err := dialX(d)
	if err != nil {
		return nil, fmt.Errorf("cannot connect to the X server %q: %w", os.Getenv("DISPLAY"), err)
	}
	x := &xconn{c: c, ext: map[string]byte{}}
	if err := x.setup(d, xauthCookie(d.number)); err != nil {
		c.Close()
		return nil, err
	}
	return x, nil
}

func (x *xconn) setup(d display, cookie []byte) error {
	name := ""
	if cookie != nil {
		name = "MIT-MAGIC-COOKIE-1"
	}
	req := make([]byte, 12)
	req[0] = 'l' // little endian
	le.PutUint16(req[2:], 11)
	le.PutUint16(req[6:], uint16(len(name)))
	le.PutUint16(req[8:], uint16(len(cookie)))
	req = append(req, name...)
	req = append(req, make([]byte, pad4(len(name)))...)
	req = append(req, cookie...)
	req = append(req, make([]byte, pad4(len(cookie)))...)
	if _, err := x.c.Write(req); err != nil {
		return err
	}
	head := make([]byte, 8)
	if _, err := io.ReadFull(x.c, head); err != nil {
		return fmt.Errorf("X setup: %w", err)
	}
	body := make([]byte, int(le.Uint16(head[6:]))*4)
	if _, err := io.ReadFull(x.c, body); err != nil {
		return fmt.Errorf("X setup: %w", err)
	}
	if head[0] != 1 {
		reason := string(body)
		if head[0] == 0 && int(head[1]) <= len(body) {
			reason = string(body[:head[1]])
		}
		return fmt.Errorf("X server refused the connection: %s", strings.TrimSpace(reason))
	}
	return x.parseSetup(body, d.screen)
}

func (x *xconn) parseSetup(b []byte, screen int) error {
	if len(b) < 32 {
		return errors.New("X setup reply too short")
	}
	vendorLen := int(le.Uint16(b[16:]))
	numScreens := int(b[20])
	numFormats := int(b[21])
	off := 32 + vendorLen + pad4(vendorLen) + 8*numFormats
	if screen >= numScreens {
		screen = 0
	}
	for i := 0; i < numScreens; i++ {
		if off+40 > len(b) {
			return errors.New("X setup reply truncated")
		}
		s := b[off:]
		if i == screen {
			x.root = le.Uint32(s[0:])
			x.width = int(le.Uint16(s[20:]))
			x.height = int(le.Uint16(s[22:]))
			return nil
		}
		numDepths := int(s[39])
		off += 40
		for j := 0; j < numDepths; j++ {
			if off+8 > len(b) {
				return errors.New("X setup reply truncated")
			}
			numVisuals := int(le.Uint16(b[off+2:]))
			off += 8 + 24*numVisuals
		}
	}
	return errors.New("X screen not found")
}

// send writes one request and returns its sequence number. Caller holds mu.
func (x *xconn) send(req []byte) (uint16, error) {
	le.PutUint16(req[2:], uint16(len(req)/4))
	if _, err := x.c.Write(req); err != nil {
		return 0, err
	}
	x.seq++
	return x.seq, nil
}

// reply reads until the reply (or error) for seq. Caller holds mu.
func (x *xconn) reply(seq uint16) ([]byte, error) {
	x.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer x.c.SetReadDeadline(time.Time{})
	for {
		head := make([]byte, 32)
		if _, err := io.ReadFull(x.c, head); err != nil {
			return nil, err
		}
		got := le.Uint16(head[2:])
		switch head[0] {
		case 0: // error
			if got == seq {
				return nil, fmt.Errorf("X error code %d", head[1])
			}
		case 1: // reply
			extra := make([]byte, int(le.Uint32(head[4:]))*4)
			if _, err := io.ReadFull(x.c, extra); err != nil {
				return nil, err
			}
			if got == seq {
				return append(head, extra...), nil
			}
		}
		// Events and errors of earlier no-reply requests are skipped.
	}
}

func (x *xconn) roundTrip(req []byte) ([]byte, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	seq, err := x.send(req)
	if err != nil {
		return nil, err
	}
	return x.reply(seq)
}

// oneWay sends a request that has no reply, then syncs with GetInputFocus so
// an X error surfaces here instead of later.
func (x *xconn) oneWay(req []byte) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	seq, err := x.send(req)
	if err != nil {
		return err
	}
	syncReq := make([]byte, 4)
	syncReq[0] = 43 // GetInputFocus
	syncSeq, err := x.send(syncReq)
	if err != nil {
		return err
	}
	x.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer x.c.SetReadDeadline(time.Time{})
	var reqErr error
	for {
		head := make([]byte, 32)
		if _, err := io.ReadFull(x.c, head); err != nil {
			return err
		}
		got := le.Uint16(head[2:])
		switch head[0] {
		case 0:
			if got == seq {
				reqErr = fmt.Errorf("X error code %d", head[1])
			}
		case 1:
			extra := make([]byte, int(le.Uint32(head[4:]))*4)
			if _, err := io.ReadFull(x.c, extra); err != nil {
				return err
			}
			if got == syncSeq {
				return reqErr
			}
		}
	}
}

// extension returns the major opcode of a named extension (0 if absent).
func (x *xconn) extension(name string) byte {
	if op, ok := x.ext[name]; ok {
		return op
	}
	req := make([]byte, 8+len(name)+pad4(len(name)))
	req[0] = 98 // QueryExtension
	le.PutUint16(req[4:], uint16(len(name)))
	copy(req[8:], name)
	var op byte
	if r, err := x.roundTrip(req); err == nil && r[8] == 1 {
		op = r[9]
	}
	x.ext[name] = op
	return op
}

func (x *xconn) internAtom(name string) (uint32, error) {
	req := make([]byte, 8+len(name)+pad4(len(name)))
	req[0] = 16 // InternAtom
	req[1] = 1  // only if exists
	le.PutUint16(req[4:], uint16(len(name)))
	copy(req[8:], name)
	r, err := x.roundTrip(req)
	if err != nil {
		return 0, err
	}
	return le.Uint32(r[8:]), nil
}

// queryPointer returns the pointer position on the root and the top-level
// window under it (0 = the root itself).
func (x *xconn) queryPointer() (pos point, child uint32, err error) {
	req := make([]byte, 8)
	req[0] = 38 // QueryPointer
	le.PutUint32(req[4:], x.root)
	r, err := x.roundTrip(req)
	if err != nil {
		return point{}, 0, err
	}
	return point{int(int16(le.Uint16(r[16:]))), int(int16(le.Uint16(r[18:])))}, le.Uint32(r[12:]), nil
}

func (x *xconn) queryTree(w uint32) ([]uint32, error) {
	req := make([]byte, 8)
	req[0] = 15 // QueryTree
	le.PutUint32(req[4:], w)
	r, err := x.roundTrip(req)
	if err != nil {
		return nil, err
	}
	n := int(le.Uint16(r[16:]))
	kids := make([]uint32, 0, n)
	for i := 0; i < n && 32+4*i+4 <= len(r); i++ {
		kids = append(kids, le.Uint32(r[32+4*i:]))
	}
	return kids, nil
}

// property returns a window property's raw value (nil if unset).
func (x *xconn) property(w, prop uint32) ([]byte, error) {
	req := make([]byte, 24)
	req[0] = 20 // GetProperty
	le.PutUint32(req[4:], w)
	le.PutUint32(req[8:], prop)
	le.PutUint32(req[12:], 0)    // AnyPropertyType
	le.PutUint32(req[16:], 0)    // offset
	le.PutUint32(req[20:], 1024) // length in 32-bit units
	r, err := x.roundTrip(req)
	if err != nil {
		return nil, err
	}
	format := int(r[1])
	n := int(le.Uint32(r[16:])) * format / 8
	if format == 0 || 32+n > len(r) {
		return nil, nil
	}
	return r[32 : 32+n], nil
}

func (x *xconn) warpPointer(p point) error {
	req := make([]byte, 24)
	req[0] = 41 // WarpPointer
	le.PutUint32(req[8:], x.root)
	le.PutUint16(req[20:], uint16(int16(p.X)))
	le.PutUint16(req[22:], uint16(int16(p.Y)))
	return x.oneWay(req)
}

// fakeInput sends an XTEST event: typ 4 = button press, 5 = release,
// 6 = motion (absolute, at p).
func (x *xconn) fakeInput(op, typ, detail byte, p point) error {
	req := make([]byte, 36)
	req[0] = op
	req[1] = 2 // XTestFakeInput
	req[4] = typ
	req[5] = detail
	if typ == 6 {
		le.PutUint32(req[12:], x.root)
		le.PutUint16(req[24:], uint16(int16(p.X)))
		le.PutUint16(req[26:], uint16(int16(p.Y)))
	}
	return x.oneWay(req)
}

// resetScreenSaver is ForceScreenSaver(Reset): restarts the idle timers.
func (x *xconn) resetScreenSaver() error {
	req := make([]byte, 4)
	req[0] = 115
	return x.oneWay(req)
}

// primaryCRTC returns the primary monitor through RandR 1.3, if any.
func (x *xconn) primaryCRTC() (rect, bool) {
	op := x.extension("RANDR")
	if op == 0 {
		return rect{}, false
	}
	ver := make([]byte, 12)
	ver[0], ver[1] = op, 0 // RRQueryVersion 1.3
	le.PutUint32(ver[4:], 1)
	le.PutUint32(ver[8:], 3)
	if _, err := x.roundTrip(ver); err != nil {
		return rect{}, false
	}
	req := make([]byte, 8)
	req[0], req[1] = op, 31 // RRGetOutputPrimary
	le.PutUint32(req[4:], x.root)
	r, err := x.roundTrip(req)
	if err != nil {
		return rect{}, false
	}
	output := le.Uint32(r[8:])
	if output == 0 {
		return rect{}, false
	}
	oi := make([]byte, 12)
	oi[0], oi[1] = op, 9 // RRGetOutputInfo
	le.PutUint32(oi[4:], output)
	r, err = x.roundTrip(oi)
	if err != nil {
		return rect{}, false
	}
	crtc := le.Uint32(r[12:])
	if crtc == 0 {
		return rect{}, false
	}
	ci := make([]byte, 12)
	ci[0], ci[1] = op, 20 // RRGetCrtcInfo
	le.PutUint32(ci[4:], crtc)
	r, err = x.roundTrip(ci)
	if err != nil {
		return rect{}, false
	}
	w, h := int(le.Uint16(r[16:])), int(le.Uint16(r[18:]))
	if w == 0 || h == 0 {
		return rect{}, false
	}
	return rect{int(int16(le.Uint16(r[12:]))), int(int16(le.Uint16(r[14:]))), w, h}, true
}
