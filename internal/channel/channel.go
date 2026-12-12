// Package channel reads and writes the tether channel file (tether.json):
// the one JSON document the listener, the agent and the supervisor share.
// Every write is a read-modify-write under an exclusive file lock that is
// compatible with the PHP CLI's flock, and object key order is preserved.
package channel

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/mrmacsi/any-loop/internal/jsonx"
)

// MaxMessages is how many recent messages user_communications keeps.
const MaxMessages = 30

// ErrUnreadable means the channel file is missing or not a JSON object.
var ErrUnreadable = errors.New("channel missing or unparseable")

// Now is the clock (replaced in tests).
var Now = time.Now

// Timestamp formats t like PHP gmdate('c'): 2026-12-12T00:12:56+00:00.
func Timestamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05-07:00") }

// LockFile takes the exclusive lock the channel uses (flock / LockFileEx), for
// other files that share the PHP CLI's locking, like the finished-tasks log.
func LockFile(f *os.File) error { return lockFile(f) }

// UnlockFile releases LockFile.
func UnlockFile(f *os.File) error { return unlockFile(f) }

// Store is one channel file.
type Store struct{ Path string }

// Read parses the channel without locking.
func (s Store) Read() (*jsonx.Object, error) {
	raw, err := os.ReadFile(s.Path)
	if err != nil {
		return nil, ErrUnreadable
	}
	doc, err := jsonx.DecodeObject(raw)
	if err != nil {
		return nil, ErrUnreadable
	}
	return doc, nil
}

// Mutate runs fn on the channel under an exclusive lock and writes the result
// back. A missing or unparseable channel returns ErrUnreadable; an error from
// fn leaves the file untouched.
func (s Store) Mutate(fn func(doc *jsonx.Object) error) error {
	if _, err := os.Stat(s.Path); err != nil {
		return ErrUnreadable
	}
	f, err := os.OpenFile(s.Path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open channel: %w", err)
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		return fmt.Errorf("lock channel: %w", err)
	}
	defer unlockFile(f)

	raw, err := io.ReadAll(f)
	if err != nil {
		return fmt.Errorf("read channel: %w", err)
	}
	doc, err := jsonx.DecodeObject(raw)
	if err != nil {
		return ErrUnreadable
	}
	if err := fn(doc); err != nil {
		return err
	}
	out, err := jsonx.Pretty(doc)
	if err != nil {
		return fmt.Errorf("encode channel: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Write(append(out, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

// Initial is a clean channel document.
func Initial(status string) *jsonx.Object {
	dryRun := jsonx.NewObject().Set("required", false).Set("commands", []any{}).Set("impact", "")
	agents := jsonx.NewObject().Set("supervisor", jsonx.NewObject()).Set("coder", jsonx.NewObject())
	return jsonx.NewObject().
		Set("status", status).
		Set("agent_reasoning", []any{}).
		Set("questions_for_user", []any{}).
		Set("next_actions", []any{}).
		Set("dry_run", dryRun).
		Set("user_communications", []any{}).
		Set("tasks", []any{}).
		Set("agents", agents)
}

// Ensure creates a clean channel at path when none exists; created reports
// whether it did.
func Ensure(path string) (created bool, err error) {
	if _, err := os.Stat(path); err == nil {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o775); err != nil {
		return false, err
	}
	out, err := jsonx.Pretty(Initial("idle"))
	if err != nil {
		return false, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return false, nil // another writer won the race
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	_, err = f.Write(append(out, '\n'))
	return err == nil, err
}

// Message is one entry of user_communications.
type Message = *jsonx.Object

// NormalizeMessages turns user_communications into well-formed messages:
// entries without a string text are dropped; missing ids, timestamps and read
// flags are filled; author is human unless it says supervisor. A plain string
// (a person typing into the file) becomes one unread message.
func NormalizeMessages(value any) []Message {
	now := Timestamp(Now())
	if s, ok := value.(string); ok {
		if trimmed := trimSpace(s); trimmed != "" {
			return []Message{jsonx.NewObject().
				Set("id", manualID(trimmed)).
				Set("text", trimmed).
				Set("received_at", now).
				Set("read", false)}
		}
		return nil
	}
	list, ok := value.([]any)
	if !ok {
		return nil
	}
	var out []Message
	for _, entry := range list {
		e, ok := entry.(*jsonx.Object)
		if !ok {
			continue
		}
		text, ok := mustString(e, "text")
		if !ok {
			continue
		}
		id := scalarString(e, "id")
		if id == "" {
			id = manualID(text)
		}
		received := scalarString(e, "received_at")
		if received == "" {
			received = now
		}
		m := jsonx.NewObject().
			Set("id", id).
			Set("text", text).
			Set("received_at", received).
			Set("read", truthy(e, "read"))
		if v := e.String("read_at"); v != "" {
			m.Set("read_at", v)
		}
		if v := e.String("image"); v != "" {
			m.Set("image", v)
		}
		author := "human"
		if e.String("author") == "supervisor" {
			author = "supervisor"
		}
		m.Set("author", author)
		out = append(out, m)
	}
	return out
}

// Unread returns the unread messages of doc.
func Unread(doc *jsonx.Object) []Message {
	var out []Message
	for _, m := range NormalizeMessages(mustGet(doc, "user_communications")) {
		if !m.Bool("read") {
			out = append(out, m)
		}
	}
	return out
}

// AppendMessage adds an unread message unless its id is already present or it
// repeats the previous message's text and image; the list is capped to
// MaxMessages.
func (s Store) AppendMessage(id, text, image, author string) error {
	switch author {
	case "human", "supervisor", "coach", "coder":
	default:
		author = "human"
	}
	return s.Mutate(func(doc *jsonx.Object) error {
		msgs := NormalizeMessages(mustGet(doc, "user_communications"))
		for _, m := range msgs {
			if m.String("id") == id {
				return nil
			}
		}
		if n := len(msgs); n > 0 && msgs[n-1].String("text") == text && msgs[n-1].String("image") == image {
			return nil
		}
		m := jsonx.NewObject().
			Set("id", id).
			Set("text", text).
			Set("received_at", Timestamp(Now())).
			Set("read", false).
			Set("author", author)
		if image != "" {
			m.Set("image", image)
		}
		msgs = append(msgs, m)
		if len(msgs) > MaxMessages {
			msgs = msgs[len(msgs)-MaxMessages:]
		}
		doc.Set("user_communications", toAny(msgs))
		return nil
	})
}

// MarkRead marks the given ids (all unread when ids is nil) read, stamping read_at.
func (s Store) MarkRead(ids []string) error {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	return s.Mutate(func(doc *jsonx.Object) error {
		msgs := NormalizeMessages(mustGet(doc, "user_communications"))
		now := Timestamp(Now())
		for _, m := range msgs {
			if (ids == nil || want[m.String("id")]) && !m.Bool("read") {
				m.Set("read", true)
				m.Set("read_at", now)
			}
		}
		doc.Set("user_communications", toAny(msgs))
		return nil
	})
}

// PruneRead drops messages read more than ttl ago (a negative ttl drops every
// read message). An unconsumed @close request is never dropped, so pruning
// cannot silently cancel a close. Read messages without read_at get one now,
// so a later pass can age them out.
func (s Store) PruneRead(ttl time.Duration) error {
	return s.Mutate(func(doc *jsonx.Object) error {
		msgs := NormalizeMessages(mustGet(doc, "user_communications"))
		keepID := ""
		if req := CloseRequest(doc); req != nil {
			keepID = req.String("id")
		}
		now := Now()
		var kept []Message
		for _, m := range msgs {
			if !m.Bool("read") || (keepID != "" && m.String("id") == keepID) {
				kept = append(kept, m)
				continue
			}
			readAt := m.String("read_at")
			if readAt == "" {
				m.Set("read_at", Timestamp(now))
				kept = append(kept, m)
				continue
			}
			t, err := time.Parse(time.RFC3339, readAt)
			if err != nil || now.Sub(t) <= ttl {
				kept = append(kept, m)
			}
		}
		doc.Set("user_communications", toAny(kept))
		return nil
	})
}

var closeCommand = regexp.MustCompile(`(?i)^@close[\s?!.]*$`)

// IsCloseCommand reports whether text is exactly an @close command.
func IsCloseCommand(text string) bool { return closeCommand.MatchString(trimSpace(text)) }

// CloseRequest is the latest human @close message, unless that exact message
// was already honored (close_request.closed_at set for its id).
func CloseRequest(doc *jsonx.Object) Message {
	var latest Message
	for _, m := range NormalizeMessages(mustGet(doc, "user_communications")) {
		if m.String("author") == "human" && IsCloseCommand(m.String("text")) {
			latest = m
		}
	}
	if latest == nil {
		return nil
	}
	if closed := doc.Object("close_request"); closed != nil &&
		scalarString(closed, "message_id") == latest.String("id") && scalarString(closed, "closed_at") != "" {
		return nil
	}
	// An @close only ends the session it was sent in: one received before the
	// current coder session started (system:start) is stale.
	if started, err := time.Parse(time.RFC3339, scalarString(doc, "session_started_at")); err == nil {
		if got, err := time.Parse(time.RFC3339, latest.String("received_at")); err == nil && got.Before(started) {
			return nil
		}
	}
	return latest
}

// DisarmClose marks the outstanding @close (if any) as used, so it cannot
// carry over into another session. reason says where it was disarmed.
func DisarmClose(doc *jsonx.Object, reason string) bool {
	req := CloseRequest(doc)
	if req == nil {
		return false
	}
	doc.Set("close_request", jsonx.NewObject().
		Set("message_id", req.String("id")).
		Set("closed_at", Timestamp(Now())).
		Set("reason", reason))
	return true
}

// StartSession records the start of a coder session and disarms any @close
// left from an earlier one.
func StartSession(doc *jsonx.Object) {
	DisarmClose(doc, "disarmed_at_start")
	doc.Set("session_started_at", Timestamp(Now()))
}

// HasUnreadHuman reports an unread message written by the human.
func HasUnreadHuman(doc *jsonx.Object) bool {
	for _, m := range Unread(doc) {
		if m.String("author") == "human" {
			return true
		}
	}
	return false
}

func manualID(text string) string {
	sum := sha1.Sum([]byte(text))
	return "manual-" + hex.EncodeToString(sum[:])[:10]
}

func mustGet(o *jsonx.Object, key string) any {
	v, _ := o.Get(key)
	return v
}

func mustString(o *jsonx.Object, key string) (string, bool) {
	v, ok := o.Get(key)
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

// scalarString casts a scalar the way PHP's (string) does; "" for null/missing.
func scalarString(o *jsonx.Object, key string) string {
	v, _ := o.Get(key)
	switch x := v.(type) {
	case string:
		return x
	case fmt.Stringer:
		return x.String()
	case bool:
		if x {
			return "1"
		}
	}
	return ""
}

// truthy casts like PHP's (bool) for the read flag.
func truthy(o *jsonx.Object, key string) bool {
	v, _ := o.Get(key)
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x != "" && x != "0"
	case fmt.Stringer:
		s := x.String()
		return s != "0" && s != "0.0"
	}
	return false
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && isSpace(s[start]) {
		start++
	}
	for end > start && isSpace(s[end-1]) {
		end--
	}
	return s[start:end]
}

// isSpace matches PHP trim()'s default set.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == 0 || c == '\x0B'
}

func toAny(msgs []Message) []any {
	out := make([]any, len(msgs))
	for i, m := range msgs {
		out[i] = m
	}
	return out
}
