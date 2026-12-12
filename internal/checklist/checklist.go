// Package checklist keeps one Telegram message per task: sent when the task
// is first seen, edited in place as its status changes, with a render hash
// so an unchanged task costs no API call. State lives in
// runtime/checklist_state.json, shared with the PHP CLI.
package checklist

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/telegram"
)

// Event is one task transition to show.
type Event struct {
	ID, Description, Status, Result string
}

// Clamp shortens text to Telegram's limit like the PHP helpers: over 4000
// characters becomes the first 3997 plus "...".
func Clamp(text string) string {
	r := []rune(text)
	if len(r) > 4000 {
		return string(r[:3997]) + "..."
	}
	return text
}

// RenderLine is one task as a Telegram message: a ticked box when completed
// (plus its result), an open box otherwise, with the status of an active task.
func RenderLine(description, status, result string) string {
	done := status == "completed"
	box := "⬜"
	if done {
		box = "✅"
	}
	hint := ""
	if !done && (status == "working" || status == "analysing") {
		hint = " (" + status + ")"
	}
	text := box + " " + strings.TrimSpace(description) + hint
	if done && strings.TrimSpace(result) != "" {
		text += "\n\nResult: " + strings.TrimSpace(result)
	}
	return Clamp(text)
}

// Apply sends or edits each event's message. Failures are skipped and retried
// on the next transition; it never fails the caller.
func Apply(ctx context.Context, client telegram.Client, chatID, stateFile string, events []Event) {
	if len(events) == 0 {
		return
	}
	state := load(stateFile)
	tracked := state.Object("tasks")
	if tracked == nil || scalar(state, "chat_id") != chatID {
		tracked = jsonx.NewObject() // ids from another chat point elsewhere
	}

	for _, ev := range events {
		if ev.ID == "" {
			continue
		}
		existing := tracked.Object(ev.ID)
		if existing == nil {
			existing = jsonx.NewObject()
		}
		desc := ev.Description
		if desc == "" {
			desc = scalar(existing, "description")
		}
		status := ev.Status
		if status == "" {
			status = scalar(existing, "status")
		}
		if status == "" {
			status = "pending"
		}
		if strings.TrimSpace(desc) == "" {
			continue
		}

		text := RenderLine(desc, status, ev.Result)
		sum := sha1.Sum([]byte(text))
		hash := hex.EncodeToString(sum[:])
		messageID, _ := strconv.Atoi(scalar(existing, "message_id"))
		if messageID > 0 && scalar(existing, "hash") == hash {
			continue
		}

		if messageID > 0 {
			resp, err := client.Call(ctx, "editMessageText", url.Values{
				"chat_id":                  {chatID},
				"message_id":               {strconv.Itoa(messageID)},
				"text":                     {text},
				"disable_web_page_preview": {"true"},
			}, 15*time.Second)
			if err != nil {
				continue
			}
			if !resp.OK {
				messageID = 0 // too old or deleted: send a fresh one
			}
		}
		if messageID == 0 {
			resp, err := client.Call(ctx, "sendMessage", url.Values{
				"chat_id":                  {chatID},
				"text":                     {text},
				"disable_web_page_preview": {"true"},
			}, 15*time.Second)
			if err != nil || !resp.OK {
				continue
			}
			res, _ := resp.Result().(map[string]any)
			if n, ok := res["message_id"].(float64); ok {
				messageID = int(n)
			}
		}
		tracked.Set(ev.ID, jsonx.NewObject().
			Set("message_id", json.Number(strconv.Itoa(messageID))).
			Set("description", desc).
			Set("status", status).
			Set("hash", hash))
	}

	out := jsonx.NewObject().
		Set("chat_id", chatID).
		Set("tasks", tracked).
		Set("updated_at", channel.Timestamp(channel.Now()))
	if b, err := jsonx.Pretty(out); err == nil {
		os.MkdirAll(filepath.Dir(stateFile), 0o775)
		os.WriteFile(stateFile, append(b, '\n'), 0o644)
	}
}

func load(path string) *jsonx.Object {
	raw, err := os.ReadFile(path)
	if err != nil {
		return jsonx.NewObject()
	}
	obj, err := jsonx.DecodeObject(raw)
	if err != nil {
		return jsonx.NewObject()
	}
	return obj
}

func scalar(o *jsonx.Object, key string) string {
	v, _ := o.Get(key)
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	}
	return ""
}
