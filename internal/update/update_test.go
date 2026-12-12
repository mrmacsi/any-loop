package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var releaseFiles = map[string]string{
	"tether/tether":             "NEW-BINARY",
	"tether/tether.exe":         "NEW-EXE",
	"tether/docs/boot.coder.md": "new boot",
	"tether/README.md":          "new readme",
	"tether/.env.example":       "TELEGRAM_BOT_TOKEN=",
	"tether/.gitignore":         "*\n",
	"../evil":                   "must be ignored",
	"tether/../../evil2":        "must be ignored",
}

func makeTarGz(t *testing.T) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range releaseFiles {
		if strings.HasSuffix(name, ".exe") {
			continue
		}
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func makeZip(t *testing.T) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range releaseFiles {
		if name == "tether/tether" {
			continue
		}
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	return buf.Bytes()
}

// server serves a fake GitHub: latest tag, the asset and checksums.txt.
func server(t *testing.T, asset string, archive []byte, corrupt bool) *httptest.Server {
	sum := sha256.Sum256(archive)
	sums := hex.EncodeToString(sum[:]) + "  " + asset + "\n" + strings.Repeat("0", 64) + "  other.zip\n"
	if corrupt {
		archive = append(append([]byte{}, archive...), 'x')
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/o/r/releases/latest":
			if r.Header.Get("User-Agent") == "" {
				w.WriteHeader(403)
				return
			}
			w.Write([]byte(`{"tag_name":"v9.9.9"}`))
		case "/o/r/releases/download/v9.9.9/" + asset:
			w.Write(archive)
		case "/o/r/releases/download/v9.9.9/checksums.txt":
			w.Write([]byte(sums))
		default:
			w.WriteHeader(404)
		}
	}))
}

// install sets up an existing install with user data that must survive.
func install(t *testing.T, bin string) string {
	dir := t.TempDir()
	files := map[string]string{
		bin:                    "OLD",
		"docs/boot.coder.md":   "old boot",
		"docs/removed-page.md": "gone after update",
		"tether.json":          `{"user_communications":[]}`,
		"runtime/offset.txt":   "42",
		"logs/listen.log":      "log",
		"../.env":              "TELEGRAM_BOT_TOKEN=secret",
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	return dir
}

func read(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

func TestUpdateUnixKeepsUserData(t *testing.T) {
	srv := server(t, "tether_linux_arm64.tar.gz", makeTarGz(t), false)
	defer srv.Close()
	src := Source{Repo: "o/r", API: srv.URL, Download: srv.URL, GOOS: "linux", GOARCH: "arm64"}
	tag, err := src.LatestTag()
	if err != nil || tag != "v9.9.9" {
		t.Fatalf("tag %q %v", tag, err)
	}
	rel, err := src.Fetch(tag)
	if err != nil {
		t.Fatal(err)
	}
	dir := install(t, "tether")
	if err := rel.Install(dir, "linux"); err != nil {
		t.Fatal(err)
	}
	checks := map[string]string{
		"tether":               "NEW-BINARY",
		"docs/boot.coder.md":   "new boot",
		"docs/removed-page.md": "<missing>",
		"README.md":            "new readme",
		"tether.json":          `{"user_communications":[]}`,
		"runtime/offset.txt":   "42",
		"logs/listen.log":      "log",
		"../.env":              "TELEGRAM_BOT_TOKEN=secret",
		"tether.new":           "<missing>",
	}
	for name, want := range checks {
		if got := read(t, filepath.Join(dir, filepath.FromSlash(name))); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	// Windows has no executable bit; elsewhere the program must be runnable.
	if st, _ := os.Stat(filepath.Join(dir, "tether")); runtime.GOOS != "windows" && st.Mode().Perm()&0o100 == 0 {
		t.Error("new program is not executable")
	}
	if read(t, filepath.Join(filepath.Dir(dir), "evil")) != "<missing>" {
		t.Error("archive escaped the install folder")
	}
}

func TestUpdateWindowsMovesOldProgramAside(t *testing.T) {
	srv := server(t, "tether_windows_amd64.zip", makeZip(t), false)
	defer srv.Close()
	src := Source{Repo: "o/r", API: srv.URL, Download: srv.URL, GOOS: "windows", GOARCH: "amd64"}
	rel, err := src.Fetch("v9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	dir := install(t, "tether.exe")
	if err := rel.Install(dir, "windows"); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "tether.exe")); got != "NEW-EXE" {
		t.Errorf("tether.exe = %q", got)
	}
	if got := read(t, filepath.Join(dir, "tether.exe.old")); got != "OLD" {
		t.Errorf("old program not kept aside: %q", got)
	}
	CleanOld(filepath.Join(dir, "tether.exe"))
	if read(t, filepath.Join(dir, "tether.exe.old")) != "<missing>" {
		t.Error("CleanOld left tether.exe.old")
	}
}

func TestDamagedDownloadChangesNothing(t *testing.T) {
	srv := server(t, "tether_darwin_arm64.tar.gz", makeTarGz(t), true)
	defer srv.Close()
	src := Source{Repo: "o/r", API: srv.URL, Download: srv.URL, GOOS: "darwin", GOARCH: "arm64"}
	if _, err := src.Fetch("v9.9.9"); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("want checksum error, got %v", err)
	}
	if _, err := (Source{Repo: "o/r", API: srv.URL, Download: srv.URL, GOOS: "linux", GOARCH: "amd64"}).Fetch("v9.9.9"); err == nil {
		t.Error("missing asset accepted")
	}
}

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v1.0.3", "v1.0.2", true},
		{"v1.0.2", "v1.0.3", false},
		{"v1.0.2", "v1.0.2", false},
		{"v1.10.0", "v1.9.9", true},
		{"v2.0.0", "dev", true},
		{"dev", "v1.0.0", false},
	}
	for _, c := range cases {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}
