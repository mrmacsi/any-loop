// Package tasks models the channel's task queue (tasks[]) and the
// finished-tasks audit log, mirroring the PHP helpers.
package tasks

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/jsonx"
)

// Statuses a task can have; Active ones count toward the single-active rule.
var (
	Statuses       = []string{"pending", "analysing", "working", "completed"}
	ActiveStatuses = []string{"analysing", "working"}
)

// IsStatus reports whether s is a known status.
func IsStatus(s string) bool { return contains(Statuses, s) }

// IsActive reports whether s is an active status.
func IsActive(s string) bool { return contains(ActiveStatuses, s) }

// NewID returns a fresh task id: t- and 8 hex characters.
func NewID(seed string) string {
	b := make([]byte, 8)
	rand.Read(b)
	sum := sha1.Sum([]byte(seed + strconv.FormatInt(time.Now().UnixNano(), 10) + hex.EncodeToString(b)))
	return "t-" + hex.EncodeToString(sum[:])[:8]
}

// Normalize turns tasks[] into well-formed tasks: entries without a string
// description are dropped, an unknown status becomes pending, missing
// timestamps become null, and recommendations is always a list.
func Normalize(value any) []*jsonx.Object {
	list, ok := value.([]any)
	if !ok {
		if obj, isObj := value.(*jsonx.Object); isObj {
			for _, k := range obj.Keys() {
				v, _ := obj.Get(k)
				list = append(list, v)
			}
		} else {
			return nil
		}
	}
	var out []*jsonx.Object
	for _, entry := range list {
		e, ok := entry.(*jsonx.Object)
		if !ok {
			continue
		}
		descV, _ := e.Get("description")
		desc, ok := descV.(string)
		if !ok {
			continue
		}
		status := stringOf(e, "status")
		if status == "" {
			status = "pending"
		}
		if !IsStatus(status) {
			status = "pending"
		}
		id := stringOf(e, "id")
		if v, _ := e.Get("id"); v == nil { // missing or null, like PHP's ??
			id = NewID(desc)
		}
		recs := []any{}
		if r, ok := e.Get("recommendations"); ok {
			switch x := r.(type) {
			case []any:
				recs = x
			case *jsonx.Object:
				for _, k := range x.Keys() {
					v, _ := x.Get(k)
					recs = append(recs, v)
				}
			}
		}
		out = append(out, jsonx.NewObject().
			Set("id", id).
			Set("description", desc).
			Set("status", status).
			Set("started_at", nullableString(e, "started_at")).
			Set("ended_at", nullableString(e, "ended_at")).
			Set("recommendations", recs))
	}
	return out
}

// Active is the single task in an active status, or nil.
func Active(ts []*jsonx.Object) *jsonx.Object {
	for _, t := range ts {
		if IsActive(t.String("status")) {
			return t
		}
	}
	return nil
}

// CommunicationOpen reports status awaiting_user or any unread message: new
// tasks must not start while this is true.
func CommunicationOpen(doc *jsonx.Object) bool {
	return doc.String("status") == "awaiting_user" || len(channel.Unread(doc)) > 0
}

// ToAny converts tasks for storing back into the document.
func ToAny(ts []*jsonx.Object) []any {
	out := make([]any, len(ts))
	for i, t := range ts {
		out[i] = t
	}
	return out
}

// AppendFinished adds record to the finished-tasks log at path under an
// exclusive lock (shared with the PHP writer).
func AppendFinished(path string, record *jsonx.Object) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := channel.LockFile(f); err != nil {
		return err
	}
	defer channel.UnlockFile(f)

	raw, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	var log []any
	if v, err := jsonx.Decode(raw); err == nil {
		switch x := v.(type) {
		case []any:
			log = x
		case *jsonx.Object:
			for _, k := range x.Keys() {
				val, _ := x.Get(k)
				log = append(log, val)
			}
		}
	}
	log = append(log, record)
	out, err := jsonx.Pretty(log)
	if err != nil {
		return fmt.Errorf("encode finished log: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.Write(append(out, '\n'))
	return err
}

func stringOf(o *jsonx.Object, key string) string {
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

func nullableString(o *jsonx.Object, key string) any {
	if s := o.String(key); s != "" {
		return s
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
