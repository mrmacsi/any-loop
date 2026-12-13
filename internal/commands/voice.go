package commands

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/proc"
	"github.com/mrmacsi/any-loop/internal/voice"
)

// VoiceSetup is voice:setup: make voice notes turn into text on this
// computer (speech model, whisper.cpp and ffmpeg).
type VoiceSetup struct{ A *app.App }

func (VoiceSetup) Name() string { return "voice:setup" }
func (VoiceSetup) Description() string {
	return "Set up voice notes -> text on this computer (downloads the speech model; whisper.cpp + ffmpeg). [--model=base|small|...] [--check]"
}
func (VoiceSetup) Usage() string { return "./tether voice:setup [--model=base] [--check]" }

func (c VoiceSetup) Run(in cli.Input, o cli.IO) int {
	state := c.A.Layout.StateDir
	find := func() voice.Tools { return voice.Find(c.A.Env.Get, state) }
	show := func(t voice.Tools) {
		line := func(name, path string) {
			if path == "" {
				o.Line(fmt.Sprintf("  %-12s missing", name))
			} else {
				o.Line(fmt.Sprintf("  %-12s %s", name, path))
			}
		}
		line("ffmpeg", t.FFmpeg)
		line("whisper-cli", t.Bin)
		line("model", t.Model)
	}
	t := find()
	o.Line("Voice notes -> text (runs on this computer, nothing is uploaded):")
	show(t)
	if in.Has("check") || firstArg(in) == "check" {
		if t.Ready() {
			o.Line("Ready.")
			return cli.OK
		}
		o.Line("Not ready. Run: tether voice")
		return cli.Error
	}

	ctx := context.Background()
	dir := voice.Dir(state)
	if t.Model == "" {
		name := in.Flag("model", voice.DefaultModel)
		if !voice.Models[name] {
			o.Error("Unknown model " + name + " (try base or small).")
			return cli.Error
		}
		dest := filepath.Join(dir, "models", "ggml-"+name+".bin")
		o.Line("Downloading the speech model (" + name + ") ...")
		err := voice.Download(ctx, voice.ModelURL(name), dest, func(done, total int64) {
			if total > 0 {
				o.Line(fmt.Sprintf("  %d / %d MB", done>>20, total>>20))
			}
		})
		if err != nil {
			o.Error("Model download failed: " + err.Error())
			return cli.Error
		}
		o.Line("  saved " + dest)
	}

	var todo []string
	switch runtime.GOOS {
	case "darwin":
		var pkgs []string
		if t.Bin == "" {
			pkgs = append(pkgs, "whisper-cpp")
		}
		if t.FFmpeg == "" {
			pkgs = append(pkgs, "ffmpeg")
		}
		if len(pkgs) > 0 {
			brew, err := exec.LookPath("brew")
			if err != nil {
				brew = "/opt/homebrew/bin/brew"
			}
			if _, err := os.Stat(brew); err != nil {
				todo = append(todo, "Install Homebrew (https://brew.sh), then run: brew install "+strings.Join(pkgs, " "))
				break
			}
			o.Line("Installing with Homebrew: " + strings.Join(pkgs, " ") + " ...")
			cmd := proc.Command(brew, append([]string{"install"}, pkgs...)...)
			cmd.Stdout, cmd.Stderr = o.Stdout, o.Stdout
			if err := cmd.Run(); err != nil {
				todo = append(todo, "Homebrew failed; run it yourself: brew install "+strings.Join(pkgs, " "))
			} else {
				recordBrew(c.A, pkgs) // tether uninstall removes them again
			}
		}
	case "windows":
		if t.Bin == "" {
			asset := voice.WindowsAsset(runtime.GOARCH)
			url, tag, err := voice.LatestAssetURL(ctx, "", asset)
			if err != nil {
				o.Error("Cannot find whisper.cpp for Windows: " + err.Error())
				return cli.Error
			}
			zip := filepath.Join(dir, asset)
			o.Line("Downloading whisper.cpp " + tag + " (" + asset + ") ...")
			if err := voice.Download(ctx, url, zip, nil); err != nil {
				o.Error("whisper.cpp download failed: " + err.Error())
				return cli.Error
			}
			bin, err := voice.InstallZip(zip, filepath.Join(dir, "whisper"))
			os.Remove(zip)
			if err != nil {
				o.Error("whisper.cpp install failed: " + err.Error())
				return cli.Error
			}
			o.Line("  installed " + bin)
		}
		if t.FFmpeg == "" {
			todo = append(todo, "Install ffmpeg: winget install --id Gyan.FFmpeg -e   (then open a new terminal and run tether voice check)")
		}
	default:
		if t.FFmpeg == "" {
			todo = append(todo, "Install ffmpeg (for example: sudo apt install ffmpeg)")
		}
		if t.Bin == "" {
			todo = append(todo, "Build whisper.cpp (https://github.com/ggml-org/whisper.cpp) and set TETHER_WHISPER_BIN in .env to its build/bin/whisper-cli")
		}
	}

	t = find()
	o.Line("")
	show(t)
	if !t.Ready() {
		for _, s := range todo {
			o.Line("TODO: " + s)
		}
		return cli.Error
	}
	// A quick real run: one second of silence must go through cleanly.
	sample := filepath.Join(dir, "check.wav")
	if out, err := proc.Command(t.FFmpeg, "-nostdin", "-y", "-loglevel", "error", "-f", "lavfi", "-i", "anullsrc=r=16000:cl=mono", "-t", "1", sample).CombinedOutput(); err != nil {
		o.Line("ffmpeg check failed: " + strings.TrimSpace(string(out)))
		return cli.Error
	}
	defer os.Remove(sample)
	start := time.Now()
	if _, err := t.Transcribe(sample, "auto", 4); err != nil {
		o.Line("Check failed: " + err.Error())
		return cli.Error
	}
	o.Line(fmt.Sprintf("Ready: voice notes will be turned into text (check took %s). No restart needed.", time.Since(start).Round(100*time.Millisecond)))
	return cli.OK
}
