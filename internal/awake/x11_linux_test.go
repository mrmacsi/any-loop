//go:build linux

package awake

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestParseDisplay(t *testing.T) {
	cases := map[string]display{
		":0":          {"", 0, 0},
		":1.2":        {"", 1, 2},
		"unix:3":      {"unix", 3, 0},
		"host:10.0":   {"host", 10, 0},
		"[::1]:0":     {"[::1]", 0, 0},
		"localhost:5": {"localhost", 5, 0},
	}
	for in, want := range cases {
		got, err := parseDisplay(in)
		if err != nil || got != want {
			t.Errorf("parseDisplay(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "0", ":x", ":0.y"} {
		if _, err := parseDisplay(bad); err == nil {
			t.Errorf("parseDisplay(%q) accepted", bad)
		}
	}
}

func xauthRecord(family uint16, addr, num, name string, data []byte) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, family)
	for _, f := range [][]byte{[]byte(addr), []byte(num), []byte(name), data} {
		binary.Write(&b, binary.BigEndian, uint16(len(f)))
		b.Write(f)
	}
	return b.Bytes()
}

func TestXauthorityPicksMatchingCookie(t *testing.T) {
	file := append(xauthRecord(256, "otherhost", "0", "MIT-MAGIC-COOKIE-1", []byte("other")),
		xauthRecord(256, "myhost", "1", "MIT-MAGIC-COOKIE-1", []byte("wrongnum"))...)
	file = append(file, xauthRecord(256, "myhost", "0", "XDM-AUTHORIZATION-1", []byte("xdm"))...)
	file = append(file, xauthRecord(256, "myhost", "0", "MIT-MAGIC-COOKIE-1", []byte("right"))...)
	entries := parseXauthority(file)
	if len(entries) != 4 {
		t.Fatalf("parsed %d entries", len(entries))
	}
	if got := string(pickCookie(entries, 0, "myhost")); got != "right" {
		t.Errorf("cookie = %q, want right", got)
	}
	// Unknown host: fall back to any cookie for the display number.
	if got := string(pickCookie(entries, 0, "elsewhere")); got != "other" {
		t.Errorf("fallback cookie = %q, want other", got)
	}
	if got := pickCookie(entries, 7, "myhost"); got != nil {
		t.Errorf("display 7 cookie = %q, want none", got)
	}
	// A truncated file keeps the complete records.
	if n := len(parseXauthority(file[:len(file)-3])); n != 3 {
		t.Errorf("truncated file parsed %d entries, want 3", n)
	}
}

func TestParseSetupFindsRootAndSize(t *testing.T) {
	vendor := "Test"
	b := make([]byte, 32)
	binary.LittleEndian.PutUint16(b[16:], uint16(len(vendor)))
	b[20] = 1 // screens
	b[21] = 1 // formats
	b = append(b, vendor...)
	b = append(b, make([]byte, pad4(len(vendor)))...)
	b = append(b, make([]byte, 8)...) // one pixmap format
	scr := make([]byte, 40)
	binary.LittleEndian.PutUint32(scr[0:], 0x1ab)
	binary.LittleEndian.PutUint16(scr[20:], 2560)
	binary.LittleEndian.PutUint16(scr[22:], 1440)
	b = append(b, scr...)
	var x xconn
	if err := x.parseSetup(b, 0); err != nil {
		t.Fatal(err)
	}
	if x.root != 0x1ab || x.width != 2560 || x.height != 1440 {
		t.Fatalf("root %#x size %dx%d", x.root, x.width, x.height)
	}
	if err := x.parseSetup(b[:40], 0); err == nil {
		t.Error("truncated setup accepted")
	}
}
