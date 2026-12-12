// Package questions normalizes questions_for_user the way the PHP CLI does,
// adding the answer-tracking fields the supervisor flow relies on.
package questions

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/mrmacsi/any-loop/internal/jsonx"
)

// Normalize returns well-formed questions: a plain string becomes a question
// with a derived id; objects get question, recommendation, asked_at,
// answered_by, answer, answered_at and human_only, plus task_id and options
// when present. Anything else is dropped.
func Normalize(value any) []*jsonx.Object {
	var list []any
	switch x := value.(type) {
	case []any:
		list = x
	case *jsonx.Object:
		for _, k := range x.Keys() {
			v, _ := x.Get(k)
			list = append(list, v)
		}
	default:
		return nil
	}

	var out []*jsonx.Object
	for _, entry := range list {
		e, ok := entry.(*jsonx.Object)
		if s, isStr := entry.(string); isStr {
			text := strings.TrimSpace(s)
			if text == "" {
				continue
			}
			e, ok = jsonx.NewObject().Set("id", shortHash(text)).Set("question", text), true
		}
		if !ok {
			continue
		}
		id, _ := e.Get("id")
		if id == nil {
			id = shortHash(Cast(get(e, "question")))
		}
		answeredBy := any(nil)
		if ab := e.String("answered_by"); ab == "human" || ab == "supervisor" {
			answeredBy = ab
		}
		answer := any(nil)
		if v, ok := get(e, "answer").(string); ok {
			answer = v
		}
		q := jsonx.NewObject().
			Set("id", id).
			Set("question", Cast(get(e, "question"))).
			Set("recommendation", Cast(get(e, "recommendation"))).
			Set("asked_at", nonEmpty(e, "asked_at")).
			Set("answered_by", answeredBy).
			Set("answer", answer).
			Set("answered_at", nonEmpty(e, "answered_at")).
			Set("human_only", !Empty(get(e, "human_only")))
		if tid := e.String("task_id"); tid != "" {
			q.Set("task_id", tid)
		}
		if opts, ok := e.Get("options"); ok {
			switch opts.(type) {
			case []any, *jsonx.Object:
				q.Set("options", opts)
			}
		}
		out = append(out, q)
	}
	return out
}

// Cast converts a JSON value to a string like PHP's (string) cast.
func Cast(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "1"
		}
		return ""
	case nil:
		return ""
	case []any, *jsonx.Object:
		return "Array"
	}
	return ""
}

// Empty is PHP's empty(): false for missing, null, false, 0, "", "0" and [].
func Empty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return !x
	case string:
		return x == "" || x == "0"
	case json.Number:
		f, err := x.Float64()
		return err == nil && f == 0
	case []any:
		return len(x) == 0
	case *jsonx.Object:
		return x.Len() == 0
	}
	return false
}

func get(o *jsonx.Object, key string) any {
	v, _ := o.Get(key)
	return v
}

func nonEmpty(o *jsonx.Object, key string) any {
	if s := o.String(key); s != "" {
		return s
	}
	return nil
}

func shortHash(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])[:6]
}
