package claudedesktop

import (
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/mrmacsi/any-loop/internal/proc"
	"golang.org/x/sys/windows"
)

//go:embed desktop_windows.ps1
var desktopScript string

func submit(ctx context.Context, prompt string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return fmt.Errorf("could not locate Windows PowerShell: %w", err)
	}
	script := utf16.Encode([]rune(desktopScript))
	encoded := make([]byte, len(script)*2)
	for i, unit := range script {
		encoded[i*2], encoded[i*2+1] = byte(unit), byte(unit>>8)
	}
	cmd := proc.Hide(exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"),
		"-NoProfile", "-NonInteractive", "-STA", "-EncodedCommand", base64.StdEncoding.EncodeToString(encoded)))
	cmd.Stdin = strings.NewReader(base64.StdEncoding.EncodeToString([]byte(prompt)))
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return errors.New("Claude Code desktop automation timed out; check the session before retrying")
	}
	switch strings.TrimSpace(string(out)) {
	case "sent":
		if err == nil {
			return nil
		}
	case "window":
		return errors.New("open one Claude Desktop window with the Code session")
	case "code":
		return errors.New("select the Code session in Claude Desktop")
	case "field":
		return errors.New("could not identify one Claude Code Prompt field")
	case "draft":
		return errors.New("the Claude Code Prompt is unreadable or has an unsent draft")
	case "focus":
		return errors.New("bring Claude Desktop to the foreground on the unlocked Windows desktop")
	case "changed":
		return errors.New("the Claude Code session changed")
	case "mismatch":
		return errors.New("the Claude Code Prompt did not match; review it before retrying")
	case "button":
		return errors.New("the Claude Code Send button was unavailable; check the session before retrying")
	case "unconfirmed":
		return errors.New("Send was clicked, but Claude Code did not confirm submission; check the session before retrying")
	}
	return errors.New("could not automate Claude Code in this Windows desktop session; check the session before retrying")
}
