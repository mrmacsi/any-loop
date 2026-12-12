package commands

import (
	"io"
	"os"
	"strings"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/jsonx"
)

// agentOwnedKeys are the channel fields the agent may write.
var agentOwnedKeys = []string{"status", "agent_reasoning", "questions_for_user", "next_actions", "dry_run", "agents"}

// StateWrite is state:write.
type StateWrite struct{ A *app.App }

func (StateWrite) Name() string { return "state:write" }
func (StateWrite) Description() string {
	return "Merge agent-owned fields into the channel under lock (JSON via stdin or --from=FILE)."
}
func (StateWrite) Usage() string {
	return "printf '%s' '<json>' | php .tether/tether state:write   (or --from=FILE)"
}

func (c StateWrite) Run(in cli.Input, o cli.IO) int {
	var raw []byte
	if from := in.Flag("from", ""); from != "" {
		b, err := os.ReadFile(from)
		if err != nil {
			o.Error("Proposal file not found: " + from)
			return cli.Error
		}
		raw = b
	} else {
		raw, _ = io.ReadAll(o.Stdin)
	}
	if strings.TrimSpace(string(raw)) == "" {
		o.Error("No proposal JSON provided (use --from=FILE or pipe via stdin).")
		return cli.Error
	}
	v, err := jsonx.Decode(raw)
	proposal, isObj := v.(*jsonx.Object)
	if _, isList := v.([]any); err != nil || (!isObj && !isList) {
		o.Error("Proposal is not valid JSON.")
		return cli.Error
	}
	if proposal == nil {
		proposal = jsonx.NewObject() // a JSON list has none of the agent keys
	}

	var applied []string
	err = c.A.Store.Mutate(func(doc *jsonx.Object) error {
		applied = nil
		for _, key := range agentOwnedKeys {
			val, ok := proposal.Get(key)
			if !ok {
				continue
			}
			current, _ := doc.Get(key)
			switch {
			case key == "agents" && isMap(val) && isMap(current):
				doc.Set(key, deepMerge(current.(*jsonx.Object), val.(*jsonx.Object)))
			case key == "questions_for_user" && isArrayLike(val):
				doc.Set(key, preserveQuestionTiming(asList(val), asList(current)))
			default:
				doc.Set(key, val)
			}
			applied = append(applied, key)
		}
		return nil
	})
	if err != nil {
		o.Error("Failed to update channel (missing/unparseable tether.json or lock failure).")
		return cli.Error
	}
	list := "(none)"
	if len(applied) > 0 {
		list = strings.Join(applied, ", ")
	}
	o.Line("Applied agent fields: " + list + ". user_communications/tasks/agents preserved.")
	return cli.OK
}

// deepMerge merges override into base: nested objects merge, everything else
// (lists, scalars) replaces.
func deepMerge(base, override *jsonx.Object) *jsonx.Object {
	for _, k := range override.Keys() {
		ov, _ := override.Get(k)
		bv, _ := base.Get(k)
		if om, ok := ov.(*jsonx.Object); ok && om.Len() > 0 {
			if bm, ok := bv.(*jsonx.Object); ok && bm.Len() > 0 {
				base.Set(k, deepMerge(bm, om))
				continue
			}
		}
		base.Set(k, ov)
	}
	return base
}

// preserveQuestionTiming keeps a re-written question's original asked_at
// (so the supervisor's grace clock is not reset) and its recorded answer,
// when its id and text match a question already in the channel. A changed
// text counts as a new question.
func preserveQuestionTiming(proposed, existing []any) []any {
	byID := map[string]*jsonx.Object{}
	for _, q := range existing {
		if obj, ok := q.(*jsonx.Object); ok {
			if id, ok := idOf(obj); ok {
				byID[id] = obj
			}
		}
	}
	out := make([]any, 0, len(proposed))
	for _, q := range proposed {
		obj, ok := q.(*jsonx.Object)
		if !ok {
			out = append(out, q)
			continue
		}
		id, ok := idOf(obj)
		prev := byID[id]
		if !ok || prev == nil {
			out = append(out, q)
			continue
		}
		if scalarField(obj, "question") == scalarField(prev, "question") {
			if at := prev.String("asked_at"); at != "" {
				obj.Set("asked_at", at)
			}
			for _, f := range []string{"answered_by", "answer", "answered_at"} {
				pv, has := prev.Get(f)
				if _, set := obj.Get(f); has && pv != nil && !set {
					obj.Set(f, pv)
				}
			}
		}
		out = append(out, obj)
	}
	return out
}

func idOf(o *jsonx.Object) (string, bool) {
	v, ok := o.Get("id")
	if !ok || v == nil {
		return "", false
	}
	return scalar(v), true
}

func scalarField(o *jsonx.Object, key string) string {
	v, _ := o.Get(key)
	return scalar(v)
}

func isMap(v any) bool { _, ok := v.(*jsonx.Object); return ok }

// isArrayLike is PHP's is_array: a JSON list or object.
func isArrayLike(v any) bool {
	switch v.(type) {
	case []any, *jsonx.Object:
		return true
	}
	return false
}

// asList returns a list's items, or an object's values in order.
func asList(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case *jsonx.Object:
		out := make([]any, 0, x.Len())
		for _, k := range x.Keys() {
			val, _ := x.Get(k)
			out = append(out, val)
		}
		return out
	}
	return nil
}
