// Package voice finds and sets up local speech-to-text for voice notes:
// whisper.cpp (whisper-cli) with a ggml model, and ffmpeg to turn Telegram's
// OGG/Opus into the WAV whisper reads. Nothing leaves the computer.
package voice

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/proc"
)

// DefaultModel is downloaded by voice:setup: multilingual, about 140 MB,
// quick on a laptop CPU. "small" (about 470 MB) is more accurate.
const DefaultModel = "base"

// Models voice:setup can fetch.
var Models = map[string]bool{"tiny": true, "base": true, "small": true, "medium": true, "tiny.en": true, "base.en": true, "small.en": true}

// ModelURL is where a ggml model is published.
func ModelURL(name string) string {
	return "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-" + name + ".bin"
}

// Tools are the programs and model transcription needs ("" = not found).
type Tools struct {
	Bin, Model, FFmpeg string
}

// Missing names what is not there, in plain words.
func (t Tools) Missing() []string {
	var out []string
	if t.FFmpeg == "" {
		out = append(out, "ffmpeg")
	}
	if t.Bin == "" {
		out = append(out, "whisper.cpp (whisper-cli)")
	}
	if t.Model == "" {
		out = append(out, "a speech model")
	}
	return out
}

// Ready reports whether voice notes can be turned into text.
func (t Tools) Ready() bool { return len(t.Missing()) == 0 }

// Dir is where voice:setup keeps its downloads (models, whisper.cpp).
func Dir(stateDir string) string { return filepath.Join(stateDir, "voice") }

// Find looks for the tools: TETHER_WHISPER_BIN / TETHER_WHISPER_MODEL /
// TETHER_FFMPEG_BIN first, then voice:setup's folder, then PATH and the
// usual install places.
func Find(env func(string) (string, bool), stateDir string) Tools {
	setting := func(key string) string {
		if v, ok := env(key); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	dir := Dir(stateDir)
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	// An explicit setting is the only place looked at for that tool.
	pick := func(key string, fallbacks ...string) string {
		if v := setting(key); v != "" {
			return firstFile(v)
		}
		return firstFile(fallbacks...)
	}
	var t Tools
	t.Bin = pick("TETHER_WHISPER_BIN",
		filepath.Join(dir, "whisper", "whisper-cli"+exe),
		filepath.Join(dir, "whisper", "Release", "whisper-cli"+exe),
		lookPath("whisper-cli"),
		lookPath("whisper-cpp"),
		"/opt/homebrew/bin/whisper-cli",
		"/usr/local/bin/whisper-cli",
		"/opt/whisper.cpp/build/bin/whisper-cli",
	)
	var models []string
	for _, m := range []string{"small", "base", "medium", "small.en", "base.en", "tiny", "tiny.en"} {
		models = append(models, filepath.Join(dir, "models", "ggml-"+m+".bin"))
	}
	t.Model = pick("TETHER_WHISPER_MODEL", append(models, "/opt/whisper-models/ggml-small.bin")...)
	t.FFmpeg = pick("TETHER_FFMPEG_BIN",
		lookPath("ffmpeg"),
		"/opt/homebrew/bin/ffmpeg",
		"/usr/local/bin/ffmpeg",
	)
	return t
}

func lookPath(name string) string {
	p, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return p
}

func firstFile(paths ...string) string {
	for _, p := range paths {
		if p == "" {
			continue
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// Transcribe turns an audio file into text ("" when it holds no speech).
func (t Tools) Transcribe(path, lang string, threads int) (string, error) {
	if !t.Ready() {
		return "", errors.New("missing " + strings.Join(t.Missing(), ", "))
	}
	if lang == "" {
		lang = "auto"
	}
	if threads < 1 {
		threads = 4
	}
	wav := strings.TrimSuffix(path, filepath.Ext(path)) + ".16k.wav"
	if out, err := proc.Command(t.FFmpeg, "-nostdin", "-y", "-loglevel", "error", "-i", path, "-ar", "16000", "-ac", "1", "-f", "wav", wav).CombinedOutput(); err != nil {
		return "", fmt.Errorf("ffmpeg: %v %s", err, strings.TrimSpace(string(out)))
	}
	defer os.Remove(wav)
	out, err := proc.Command(t.Bin, "-m", t.Model, "-f", wav, "-t", fmt.Sprint(threads), "-l", lang, "-nt", "-np").Output()
	if err != nil {
		return "", fmt.Errorf("whisper-cli: %v", err)
	}
	var parts []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, " "), nil
}

// Download saves url to dest (via a .part file), refusing tiny results.
func Download(ctx context.Context, url, dest string, progress func(done, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	part := dest + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	var done int64
	buf := make([]byte, 1<<20)
	last := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return werr
			}
			done += int64(n)
			if progress != nil && time.Since(last) > 2*time.Second {
				progress(done, resp.ContentLength)
				last = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			os.Remove(part)
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if done < 1<<20 {
		os.Remove(part)
		return fmt.Errorf("download %s: only %d bytes", url, done)
	}
	return os.Rename(part, dest)
}

// WindowsAsset is the whisper.cpp release file for this Windows machine.
func WindowsAsset(goarch string) string {
	if goarch == "arm64" {
		return "whisper-bin-win-cpu-arm64.zip"
	}
	return "whisper-bin-x64.zip"
}

// LatestAssetURL finds the newest whisper.cpp release that has asset.
func LatestAssetURL(ctx context.Context, api, asset string) (string, string, error) {
	if api == "" {
		api = "https://api.github.com"
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", api+"/repos/ggml-org/whisper.cpp/releases?per_page=20", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	if tok := os.Getenv("GITHUB_TOKEN"); tok != "" && api == "https://api.github.com" {
		req.Header.Set("Authorization", "Bearer "+tok) // avoids the anonymous rate limit
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", fmt.Errorf("GitHub releases: HTTP %d", resp.StatusCode)
	}
	var releases []struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return "", "", err
	}
	for _, r := range releases {
		for _, a := range r.Assets {
			if a.Name == asset {
				return a.URL, r.Tag, nil
			}
		}
	}
	return "", "", errors.New("no whisper.cpp release has " + asset)
}

// InstallZip unpacks a whisper.cpp Windows zip into dir, flattening it so
// whisper-cli.exe and its DLLs sit together in dir.
func InstallZip(zipPath, dir string) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer zr.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	bin := ""
	for _, f := range zr.File {
		// Only the file name is kept, so no entry can land outside dir.
		base := path.Base(strings.ReplaceAll(f.Name, `\`, "/"))
		ext := strings.ToLower(filepath.Ext(base))
		if f.FileInfo().IsDir() || (ext != ".exe" && ext != ".dll") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		data, err := io.ReadAll(io.LimitReader(rc, 512<<20))
		rc.Close()
		if err != nil {
			return "", err
		}
		dest := filepath.Join(dir, base)
		if err := os.WriteFile(dest, data, 0o755); err != nil {
			return "", err
		}
		if strings.EqualFold(base, "whisper-cli.exe") {
			bin = dest
		}
	}
	if bin == "" {
		return "", errors.New("whisper-cli.exe not found in the zip")
	}
	return bin, nil
}
