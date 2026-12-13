package listener

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/notifier"
)

// The owner lock: only the owner's Telegram account may give orders. Anyone
// else gets no reply at all (the bot must not reveal that it listens), and
// the owner gets one alert per stranger every StrangerAlertEvery.

// StrangerAlertEvery is how often one stranger can trigger an alert.
const StrangerAlertEvery = 6 * time.Hour

// Owners resolves the Telegram user ids allowed to give orders. ownerEnv is
// TELEGRAM_OWNER_ID (comma-separated ids). When it is empty and chatID is a
// private chat (a positive id), the chat id is the owner's user id. It
// returns nil when no owner is known (a group chat without
// TELEGRAM_OWNER_ID): the lock is then off.
func Owners(ownerEnv, chatID string) map[string]bool {
	owners := map[string]bool{}
	for _, id := range strings.Split(ownerEnv, ",") {
		if id = strings.TrimSpace(id); isUserID(id) {
			owners[id] = true
		}
	}
	if len(owners) == 0 && isUserID(strings.TrimSpace(chatID)) {
		owners[strings.TrimSpace(chatID)] = true
	}
	if len(owners) == 0 {
		return nil
	}
	return owners
}

// isUserID reports whether s is a positive integer (user ids and private
// chat ids are positive; group ids are negative).
func isUserID(s string) bool {
	n, err := strconv.ParseInt(s, 10, 64)
	return err == nil && n > 0
}

// allowed reports whether the sender (a Telegram User object) may give
// orders. With no owners configured everyone in the chat is allowed.
func (l Listener) allowed(from map[string]any) bool {
	if l.Owners == nil {
		return true
	}
	return l.Owners[strOf(from["id"])]
}

// stranger logs a blocked sender and alerts the owner, at most once per
// StrangerAlertEvery per sender. It never replies to the stranger.
func (l Listener) stranger(ctx context.Context, updateID int, from map[string]any, text string) {
	id := strOf(from["id"])
	who := describeUser(from)
	l.Log(fmt.Sprintf("Blocked message from %s (update %d): %q", who, updateID, snippet(text)))
	if id == "" || l.Owners == nil {
		return
	}
	path := filepath.Join(l.Layout.RuntimeDir(), "strangers.json")
	seen := map[string]int64{}
	if b, err := os.ReadFile(path); err == nil {
		json.Unmarshal(b, &seen)
	}
	now := time.Now()
	if last, ok := seen[id]; ok && now.Sub(time.Unix(last, 0)) < StrangerAlertEvery {
		return
	}
	seen[id] = now.Unix()
	if b, err := json.Marshal(seen); err == nil {
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, b, 0o644)
	}
	alert := "Blocked a message from someone who isn't you: " + who + ". They got no reply and nothing was run."
	if s := snippet(text); s != "" {
		alert += "\nTheir message: \"" + s + "\""
	}
	sender := notifier.Sender{Client: l.Client, ChatID: l.ChatID}
	if ok, _, err := sender.SendTextChunks(ctx, alert); err != nil || !ok {
		l.Log("Could not send the stranger alert.")
	}
}

// describeUser renders a Telegram User as "Name (@username, id 123)".
func describeUser(from map[string]any) string {
	name := strings.TrimSpace(strOf(from["first_name"]) + " " + strOf(from["last_name"]))
	var tags []string
	if u := strOf(from["username"]); u != "" {
		tags = append(tags, "@"+u)
	}
	if id := strOf(from["id"]); id != "" {
		tags = append(tags, "id "+id)
	}
	if name == "" {
		name = "unknown sender"
	}
	if len(tags) == 0 {
		return name
	}
	return name + " (" + strings.Join(tags, ", ") + ")"
}
