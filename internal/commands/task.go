package commands

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mrmacsi/any-loop/internal/app"
	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/checklist"
	"github.com/mrmacsi/any-loop/internal/cli"
	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/questions"
	"github.com/mrmacsi/any-loop/internal/tasks"
)

// Task exit codes beyond the generic ones.
const (
	blockedActiveTask        = 3
	blockedOpenCommunication = 4
)

var taskDescriptions = map[string]string{
	"list":     "Show the task queue with statuses and prior Q&A recommendations.",
	"add":      `Enqueue one or more tasks ("desc" "desc2" ...). Prints ids.`,
	"start":    "Start a task (gates: one active task, no open communication). [--status=analysing] [--force]",
	"set":      "Atomically set status on one or more tasks. <id[,id2]> <status> [--force]",
	"complete": `Complete tasks: stamp, log to finished_tasks.json, remove. [--result="..."]`,
	"resolve":  `Fold question answers into a task's recommendations. <id> --answers='{"qid":"..."}'`,
}

// TaskCommands returns task:list, add, start, set, complete and resolve.
func TaskCommands(a *app.App) []cli.Command {
	var out []cli.Command
	for _, sub := range []string{"list", "add", "start", "set", "complete", "resolve"} {
		out = append(out, Task{A: a, Sub: sub})
	}
	return out
}

// Task is one task:<sub> command.
type Task struct {
	A    *app.App
	Sub  string
	json bool
}

func (t Task) Name() string        { return "task:" + t.Sub }
func (t Task) Description() string { return taskDescriptions[t.Sub] }
func (t Task) Usage() string {
	return "php .tether/tether task:" + t.Sub + " [args] [--no-notify] [--json]"
}

// errStop aborts a mutate without writing; the outcome is in the closure.
var errStop = errors.New("stop")

func (t Task) Run(in cli.Input, o cli.IO) int {
	t.json = in.Has("json")
	pos := in.Positionals()
	first := ""
	if len(pos) > 0 {
		first = pos[0]
	}
	switch t.Sub {
	case "list":
		return t.list(o)
	case "add":
		return t.add(pos, o)
	case "start":
		return t.start(first, in.Flag("status", "working"), in.Has("force"), o)
	case "set":
		return t.set(pos, in.Has("force"), o)
	case "complete":
		return t.complete(pos, in.Flag("result", ""), o)
	case "resolve":
		return t.resolve(first, in.Flag("answers", ""), o)
	}
	return t.fail(o, "Unknown command: "+t.Sub, cli.Error)
}

func (t Task) fail(o cli.IO, msg string, code int) int {
	if t.json {
		out, _ := jsonx.Compact(jsonx.NewObject().Set("ok", false).Set("error", msg).Set("code", code))
		fmt.Fprintf(o.Stdout, "%s\n", out)
	} else {
		o.Error(msg)
	}
	return code
}

func (t Task) emitOK(o cli.IO, payload *jsonx.Object) int {
	out := jsonx.NewObject().Set("ok", true)
	for _, k := range payload.Keys() {
		v, _ := payload.Get(k)
		out.Set(k, v)
	}
	printJSON(o, out)
	return cli.OK
}

func (t Task) announce(events []checklist.Event) {
	if len(events) == 0 {
		return
	}
	creds, err := t.A.Credentials("")
	if err != nil {
		return
	}
	state := filepath.Join(t.A.Layout.RuntimeDir(), "checklist_state.json")
	checklist.Apply(context.Background(), t.A.Telegram(creds.Token), creds.ChatID, state, events)
}

// announceIDs shows ids at status, looking descriptions up in the channel.
func (t Task) announceIDs(ids []string, status string) {
	doc, err := t.A.Store.Read()
	if err != nil {
		return
	}
	byID := map[string]string{}
	for _, task := range tasks.Normalize(get(doc, "tasks")) {
		byID[task.String("id")] = task.String("description")
	}
	var events []checklist.Event
	for _, id := range ids {
		if desc, ok := byID[id]; ok {
			events = append(events, checklist.Event{ID: id, Description: desc, Status: status})
		}
	}
	t.announce(events)
}

func formatRecommendations(recs []any) string {
	var b strings.Builder
	for r, round := range recs {
		var items []any
		if obj, ok := round.(*jsonx.Object); ok {
			if inner, ok := obj.Get("items"); ok {
				items = asList(inner)
			} else {
				items = asList(obj)
			}
		} else {
			items = asList(round)
		}
		fmt.Fprintf(&b, "    recommendations (round %d):\n", r+1)
		for _, it := range items {
			item, ok := it.(*jsonx.Object)
			if !ok {
				continue
			}
			q := questions.Cast(get(item, "question"))
			line := "      - Q" + questions.Cast(get(item, "id")) + ": " + questions.Cast(get(item, "answer"))
			if q != "" {
				line += "   [" + q + "]"
			}
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

func (t Task) list(o cli.IO) int {
	doc, err := t.A.Store.Read()
	if err != nil {
		return t.fail(o, "Channel missing or unparseable.", cli.Error)
	}
	ts := tasks.Normalize(get(doc, "tasks"))
	active := tasks.Active(ts)
	if t.json {
		var activeID any
		if active != nil {
			activeID = active.String("id")
		}
		return t.emitOK(o, jsonx.NewObject().
			Set("tasks", tasks.ToAny(ts)).
			Set("active", activeID).
			Set("comm_open", tasks.CommunicationOpen(doc)))
	}
	if len(ts) == 0 {
		o.Line("(no tasks)")
		return cli.OK
	}
	for _, task := range ts {
		marker := " "
		if active != nil && task.String("id") == active.String("id") {
			marker = "*"
		}
		o.Line(fmt.Sprintf("%s [%s] %-9s %s", marker, task.String("id"), task.String("status"), task.String("description")))
		fmt.Fprint(o.Stdout, formatRecommendations(task.Array("recommendations")))
	}
	if tasks.CommunicationOpen(doc) {
		o.Line("(communication open: new tasks gated)")
	}
	return cli.OK
}

func (t Task) add(args []string, o cli.IO) int {
	var descs []string
	for _, d := range args {
		if d = strings.TrimSpace(d); d != "" {
			descs = append(descs, d)
		}
	}
	if len(descs) == 0 {
		return t.fail(o, `Usage: tether task:add "description" ["description2" ...]`, cli.Error)
	}
	ids := make([]string, len(descs))
	for i, d := range descs {
		ids[i] = tasks.NewID(d)
	}
	err := t.A.Store.Mutate(func(doc *jsonx.Object) error {
		ts := tasks.Normalize(get(doc, "tasks"))
		for i, d := range descs {
			ts = append(ts, jsonx.NewObject().
				Set("id", ids[i]).
				Set("description", d).
				Set("status", "pending").
				Set("started_at", nil).
				Set("ended_at", nil).
				Set("recommendations", []any{}))
		}
		doc.Set("tasks", tasks.ToAny(ts))
		return nil
	})
	if err != nil {
		return t.fail(o, "Failed to add task(s).", cli.Error)
	}

	events := make([]checklist.Event, len(descs))
	for i, d := range descs {
		events[i] = checklist.Event{ID: ids[i], Description: d, Status: "pending"}
	}
	t.announce(events)

	if t.json {
		return t.emitOK(o, jsonx.NewObject().
			Set("ids", stringsAny(ids)).
			Set("message", fmt.Sprintf("Added %d task(s): %s", len(ids), strings.Join(ids, ", "))))
	}
	for i, d := range descs {
		o.Line("Added " + ids[i] + " (pending): " + d)
	}
	return cli.OK
}

func (t Task) start(id, status string, force bool, o cli.IO) int {
	if id == "" {
		return t.fail(o, "Usage: tether task:start <id> [--status=working|analysing] [--force]", cli.Error)
	}
	if !tasks.IsActive(status) {
		return t.fail(o, "start --status must be analysing or working.", cli.Error)
	}
	code, msg := 0, ""
	err := t.A.Store.Mutate(func(doc *jsonx.Object) error {
		ts := tasks.Normalize(get(doc, "tasks"))
		if !force && tasks.CommunicationOpen(doc) {
			code, msg = blockedOpenCommunication, "Blocked: a communication is open (awaiting_user or unread message). Resolve it or use --force."
			return errStop
		}
		if active := tasks.Active(ts); !force && active != nil && active.String("id") != id {
			code, msg = blockedActiveTask, fmt.Sprintf("Blocked: task %s is already %s. Finish it or use --force.", active.String("id"), active.String("status"))
			return errStop
		}
		found := false
		for _, task := range ts {
			if task.String("id") == id {
				task.Set("status", status)
				if v, _ := task.Get("started_at"); v == nil {
					task.Set("started_at", channel.Timestamp(channel.Now()))
				}
				task.Set("ended_at", nil)
				found = true
			}
		}
		if !found {
			code, msg = cli.Error, "No task with id "+id+"."
			return errStop
		}
		doc.Set("tasks", tasks.ToAny(ts))
		msg = "Task " + id + " -> " + status + "."
		return nil
	})
	if code != 0 {
		return t.fail(o, msg, code)
	}
	if err != nil {
		return t.fail(o, "Failed to start task.", cli.Error)
	}

	t.announceIDs([]string{id}, status)

	recs := ""
	if doc, err := t.A.Store.Read(); err == nil {
		for _, task := range tasks.Normalize(get(doc, "tasks")) {
			if task.String("id") == id {
				recs = formatRecommendations(task.Array("recommendations"))
				break
			}
		}
	}
	if t.json {
		return t.emitOK(o, jsonx.NewObject().
			Set("ids", []any{id}).
			Set("status", status).
			Set("message", msg).
			Set("recommendations_text", recs))
	}
	o.Line(msg)
	fmt.Fprint(o.Stdout, recs)
	return cli.OK
}

func (t Task) set(pos []string, force bool, o cli.IO) int {
	const usage = "Usage: tether task:set <id[,id2,...]> [<id3> ...] <status>"
	if len(pos) < 2 {
		return t.fail(o, usage, cli.Error)
	}
	status := pos[len(pos)-1]
	ids := cli.ParseInput(pos[:len(pos)-1]).IDList()
	if len(ids) == 0 || status == "" {
		return t.fail(o, usage, cli.Error)
	}
	if !tasks.IsStatus(status) {
		return t.fail(o, "status must be one of: "+strings.Join(tasks.Statuses, ", "), cli.Error)
	}
	if !force && tasks.IsActive(status) && len(ids) > 1 {
		return t.fail(o, "Refusing to set multiple tasks active at once (single-active invariant). Use --force.", cli.Error)
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}

	code, msg := 0, ""
	err := t.A.Store.Mutate(func(doc *jsonx.Object) error {
		ts := tasks.Normalize(get(doc, "tasks"))
		if active := tasks.Active(ts); !force && tasks.IsActive(status) && active != nil && !want[active.String("id")] {
			code, msg = blockedActiveTask, fmt.Sprintf("Blocked: task %s is already %s. Use --force.", active.String("id"), active.String("status"))
			return errStop
		}
		var found []string
		seen := map[string]bool{}
		for _, task := range ts {
			id := task.String("id")
			if !want[id] {
				continue
			}
			task.Set("status", status)
			if tasks.IsActive(status) {
				if v, _ := task.Get("started_at"); v == nil {
					task.Set("started_at", channel.Timestamp(channel.Now()))
				}
			}
			found = append(found, id)
			seen[id] = true
		}
		var missing []string
		for _, id := range ids {
			if !seen[id] {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			code, msg = cli.Error, "No task with id: "+strings.Join(missing, ", ")
			return errStop
		}
		doc.Set("tasks", tasks.ToAny(ts))
		msg = "Set " + strings.Join(found, ", ") + " -> " + status + "."
		return nil
	})
	if code != 0 {
		return t.fail(o, msg, code)
	}
	if err != nil {
		return t.fail(o, "Failed to set status.", cli.Error)
	}

	t.announceIDs(ids, status)
	if t.json {
		return t.emitOK(o, jsonx.NewObject().Set("ids", stringsAny(ids)).Set("status", status).Set("message", msg))
	}
	o.Line(msg)
	return cli.OK
}

func (t Task) complete(pos []string, result string, o cli.IO) int {
	ids := cli.ParseInput(pos).IDList()
	if len(ids) == 0 {
		return t.fail(o, `Usage: tether task:complete <id[,id2,...]> [<id3> ...] [--result="what was done"]`, cli.Error)
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}

	var captured []*jsonx.Object
	err := t.A.Store.Mutate(func(doc *jsonx.Object) error {
		captured = nil
		var kept []*jsonx.Object
		for _, task := range tasks.Normalize(get(doc, "tasks")) {
			if !want[task.String("id")] {
				kept = append(kept, task)
				continue
			}
			ended := channel.Timestamp(channel.Now())
			task.Set("status", "completed")
			if v, _ := task.Get("started_at"); v == nil {
				task.Set("started_at", ended)
			}
			task.Set("ended_at", ended)
			task.Set("result", result).Set("completed_at", ended)
			captured = append(captured, task)
		}
		doc.Set("tasks", tasks.ToAny(kept))
		return nil
	})
	if err != nil {
		return t.fail(o, "Failed to update channel.", cli.Error)
	}
	if len(captured) == 0 {
		return t.fail(o, "No task with id: "+strings.Join(ids, ", "), cli.Error)
	}

	done := map[string]bool{}
	var completedIDs []string
	for _, task := range captured {
		completedIDs = append(completedIDs, task.String("id"))
		done[task.String("id")] = true
	}
	var missing []string
	for _, id := range ids {
		if !done[id] {
			missing = append(missing, id)
		}
	}

	finished := filepath.Join(t.A.Layout.RuntimeDir(), "finished_tasks.json")
	for _, task := range captured {
		if err := mkdirFor(finished); err != nil || tasks.AppendFinished(finished, task) != nil {
			return t.fail(o, "Task removed from channel but FAILED to write finished log for "+task.String("id")+".", cli.Error)
		}
	}

	o.Line("Completed " + strings.Join(completedIDs, ", ") + "; logged to finished_tasks.json and removed from channel.")
	if len(missing) > 0 {
		o.Line("Warning: no task found for: " + strings.Join(missing, ", "))
	}
	o.Line(`REMINDER: commit this task's changes now (git add -A && git commit -m "<type>: ..."), then start the next task.`)

	if doc, err := t.A.Store.Read(); err == nil {
		if unread := channel.Unread(doc); len(unread) > 0 {
			o.Line("")
			o.Line(fmt.Sprintf("UNREAD MESSAGES (%d - arrived while you worked; NOT marked read):", len(unread)))
			for _, m := range unread {
				text := strings.NewReplacer("\r", " ", "\n", " ").Replace(m.String("text"))
				line := "  [" + m.String("author") + "] " + m.String("id") + ": " + text
				if img := m.String("image"); img != "" {
					line += " (image: " + img + ")"
				}
				o.Line(line)
			}
			o.Line("Handle these BEFORE the next task; mark read via tether inbox:mark-read <ids>.")
		}
	}

	events := make([]checklist.Event, len(captured))
	for i, task := range captured {
		events[i] = checklist.Event{ID: task.String("id"), Description: task.String("description"), Status: "completed", Result: task.String("result")}
	}
	t.announce(events)
	return cli.OK
}

func (t Task) resolve(taskID, answersJSON string, o cli.IO) int {
	if taskID == "" {
		return t.fail(o, `Usage: tether task:resolve <id> --answers='{"<qid>":"<answer>"}'`, cli.Error)
	}
	if answersJSON == "" {
		answersJSON = "{}"
	}
	parsed, err := jsonx.Decode([]byte(answersJSON))
	answers := map[string]string{}
	switch x := parsed.(type) {
	case *jsonx.Object:
		for _, k := range x.Keys() {
			v, _ := x.Get(k)
			answers[k] = answerText(v)
		}
	case []any:
		for i, v := range x {
			answers[fmt.Sprint(i)] = answerText(v)
		}
	}
	if err != nil || len(answers) == 0 {
		return t.fail(o, `resolve needs --answers='{"<qid>":"<answer>"}' (non-empty JSON object).`, cli.Error)
	}

	code, msg := 0, ""
	var resolved []any
	var round []any
	err = t.A.Store.Mutate(func(doc *jsonx.Object) error {
		ts := tasks.Normalize(get(doc, "tasks"))
		var task *jsonx.Object
		for _, tk := range ts {
			if tk.String("id") == taskID {
				task = tk
				break
			}
		}
		if task == nil {
			code, msg = cli.Error, "No task with id "+taskID+"."
			return errStop
		}
		var kept []any
		round, resolved = nil, nil
		for _, q := range questions.Normalize(get(doc, "questions_for_user")) {
			qid := questions.Cast(get(q, "id"))
			ans, has := answers[qid]
			if q.String("task_id") == taskID && qid != "" && has {
				round = append(round, jsonx.NewObject().
					Set("id", qid).
					Set("question", q.String("question")).
					Set("recommendation", q.String("recommendation")).
					Set("answer", ans).
					Set("answered_at", channel.Timestamp(channel.Now())))
				resolved = append(resolved, qid)
				continue
			}
			kept = append(kept, q)
		}
		if len(round) == 0 {
			code, msg = cli.Error, "No questions linked to "+taskID+" matched the given answer ids."
			return errStop
		}
		recs := append(task.Array("recommendations"), jsonx.NewObject().
			Set("resolved_at", channel.Timestamp(channel.Now())).
			Set("items", round))
		task.Set("recommendations", recs)
		doc.Set("tasks", tasks.ToAny(ts))
		if kept == nil {
			kept = []any{}
		}
		doc.Set("questions_for_user", kept)
		msg = fmt.Sprintf("Folded %d answer(s) into %s and cleared them.", len(round), taskID)
		return nil
	})
	if code != 0 {
		return t.fail(o, msg, code)
	}
	if err != nil {
		return t.fail(o, "Failed to resolve questions.", cli.Error)
	}
	if t.json {
		return t.emitOK(o, jsonx.NewObject().
			Set("task_id", taskID).
			Set("resolved", resolved).
			Set("round", round).
			Set("message", msg))
	}
	o.Line(msg)
	for _, it := range round {
		item := it.(*jsonx.Object)
		o.Line("  Q" + item.String("id") + ": " + item.String("answer"))
	}
	return cli.OK
}

func answerText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := jsonx.Compact(v)
	return string(b)
}

func get(o *jsonx.Object, key string) any {
	v, _ := o.Get(key)
	return v
}
