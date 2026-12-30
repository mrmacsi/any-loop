// Package claudedesktop submits a prompt to the open Claude Code Desktop composer.
package claudedesktop

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode"
)

var submitMu sync.Mutex

// Submit fills the empty Prompt field and clicks Send in Claude Desktop's Code view.
func Submit(ctx context.Context, prompt string) error {
	prompt = strings.ReplaceAll(prompt, "\r\n", "\n")
	if strings.TrimSpace(prompt) == "" {
		return errors.New("use /type followed by a message")
	}
	if strings.ContainsFunc(prompt, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return errors.New("the prompt contains unsupported control characters")
	}
	submitMu.Lock()
	defer submitMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	return submit(ctx, prompt)
}
