package voice

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestFindPrefersSetupFolderAndExplicitSettingsWin(t *testing.T) {
	state := t.TempDir()
	model := filepath.Join(Dir(state), "models", "ggml-base.bin")
	os.MkdirAll(filepath.Dir(model), 0o755)
	os.WriteFile(model, []byte("m"), 0o644)
	got := Find(env(nil), state)
	if got.Model != model {
		t.Errorf("model = %q, want the voice:setup download", got.Model)
	}
	// An explicit setting that points nowhere means "missing", even when
	// something else is installed.
	got = Find(env(map[string]string{"TETHER_WHISPER_MODEL": "/nonexistent", "TETHER_FFMPEG_BIN": "/nonexistent", "TETHER_WHISPER_BIN": "/nonexistent"}), state)
	if got.Model != "" || got.FFmpeg != "" || got.Bin != "" || got.Ready() {
		t.Errorf("explicit missing settings found %+v", got)
	}
	if m := strings.Join(got.Missing(), ", "); m != "ffmpeg, whisper.cpp (whisper-cli), a speech model" {
		t.Errorf("Missing = %q", m)
	}
}

func TestTranscribeNotReady(t *testing.T) {
	if _, err := (Tools{}).Transcribe("x.oga", "", 0); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("err = %v", err)
	}
}

func TestWindowsAsset(t *testing.T) {
	if WindowsAsset("amd64") != "whisper-bin-x64.zip" || WindowsAsset("arm64") != "whisper-bin-win-cpu-arm64.zip" {
		t.Error("WindowsAsset")
	}
}

func TestInstallZipFlattens(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{"Release/whisper-cli.exe": "exe", "Release/ggml.dll": "dll", "Release/readme.txt": "x", "../evil.exe": "no"} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "w.zip")
	os.WriteFile(zipPath, buf.Bytes(), 0o644)
	out := filepath.Join(dir, "whisper")
	bin, err := InstallZip(zipPath, out)
	if err != nil || bin != filepath.Join(out, "whisper-cli.exe") {
		t.Fatalf("InstallZip = %q, %v", bin, err)
	}
	if _, err := os.Stat(filepath.Join(out, "ggml.dll")); err != nil {
		t.Error("dll not installed next to the exe")
	}
	if _, err := os.Stat(filepath.Join(out, "readme.txt")); err == nil {
		t.Error("non-binary file installed")
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.exe")); err == nil {
		t.Error("zip entry escaped the folder")
	}
}

func TestDownload(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 2<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Write(big)
		case "/tiny":
			w.Write([]byte("<html>error</html>"))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	dest := filepath.Join(dir, "m", "model.bin")
	if err := Download(context.Background(), srv.URL+"/ok", dest, nil); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(dest); info == nil || info.Size() != int64(len(big)) {
		t.Error("downloaded size wrong")
	}
	if err := Download(context.Background(), srv.URL+"/tiny", filepath.Join(dir, "t.bin"), nil); err == nil {
		t.Error("tiny download accepted")
	}
	if err := Download(context.Background(), srv.URL+"/404", filepath.Join(dir, "n.bin"), nil); err == nil {
		t.Error("404 accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "t.bin")); err == nil {
		t.Error("failed download left a file")
	}
}

func TestLatestAssetURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"tag_name":"v2","assets":[]},{"tag_name":"b1","assets":[{"name":"whisper-bin-x64.zip","browser_download_url":"https://x/w.zip"}]}]`))
	}))
	defer srv.Close()
	url, tag, err := LatestAssetURL(context.Background(), srv.URL, "whisper-bin-x64.zip")
	if err != nil || url != "https://x/w.zip" || tag != "b1" {
		t.Errorf("= %q %q %v", url, tag, err)
	}
	if _, _, err := LatestAssetURL(context.Background(), srv.URL, "nope.zip"); err == nil {
		t.Error("missing asset found")
	}
}

// TestRealTranscribe runs the real tools on VOICE_REAL_FILE (skipped
// otherwise) and checks the text holds VOICE_REAL_WANT.
func TestRealTranscribe(t *testing.T) {
	file, state := os.Getenv("VOICE_REAL_FILE"), os.Getenv("VOICE_REAL_STATE")
	if file == "" {
		t.Skip("set VOICE_REAL_FILE (and VOICE_REAL_STATE) to run")
	}
	tools := Find(env(nil), state)
	text, err := tools.Transcribe(file, "auto", 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("transcript: %q", text)
	if want := os.Getenv("VOICE_REAL_WANT"); !strings.Contains(strings.ToLower(text), strings.ToLower(want)) {
		t.Errorf("transcript %q lacks %q", text, want)
	}
}
