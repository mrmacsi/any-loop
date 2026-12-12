// Package supervisor holds the supervisor's decisions and channel writes:
// which questions it may answer (after the human's grace window, unless
// summoned), recording answers and reminders, the progress-report cadence,
// self-anchors and the rule-file watchdog. A fresh human message always wins.
package supervisor

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mrmacsi/any-loop/internal/channel"
	"github.com/mrmacsi/any-loop/internal/jsonx"
	"github.com/mrmacsi/any-loop/internal/questions"
	"github.com/mrmacsi/any-loop/internal/tasks"
)

// Settings are the supervisor's cadences.
type Settings struct {
	Grace, RemindEvery, ReportEvery time.Duration
	Handle                          string // TELEGRAM_SUPERVISOR_HANDLE, lowercase
}

// Heartbeat stamps agents.<role>.last_seen.
func Heartbeat(s channel.Store, role string) {
	if role != "supervisor" {
		role = "coder"
	}
	s.Mutate(func(d *jsonx.Object) error {
		agent(d, role).Set("last_seen", now())
		return nil
	})
}

// agent returns agents.<role>, creating it (and agents) when missing.
func agent(d *jsonx.Object, role string) *jsonx.Object {
	agents := d.Object("agents")
	if agents == nil {
		agents = jsonx.NewObject()
		d.Set("agents", agents)
	}
	a := agents.Object(role)
	if a == nil {
		a = jsonx.NewObject()
		agents.Set(role, a)
	}
	return a
}

func now() string { return channel.Timestamp(channel.Now()) }

func get(o *jsonx.Object, key string) any {
	v, _ := o.Get(key)
	return v
}

// StampMissingAskedAt starts the grace clock on open questions the coder left
// without asked_at, so they can become answerable. Returns their ids.
func StampMissingAskedAt(s channel.Store) []string {
	var stamped []string
	s.Mutate(func(d *jsonx.Object) error {
		qs := questions.Normalize(get(d, "questions_for_user"))
		if len(qs) == 0 {
			return nil
		}
		t := now()
		for _, q := range qs {
			if get(q, "answered_by") == nil && get(q, "asked_at") == nil {
				q.Set("asked_at", t)
				stamped = append(stamped, questions.Cast(get(q, "id")))
			}
		}
		if len(stamped) > 0 {
			d.Set("questions_for_user", toAny(qs))
		}
		return nil
	})
	return stamped
}

// IsSummon: the human addressed the supervisor (bot handle, @supervisor, or
// a "supervisor:" prefix), asking it to act now.
func (st Settings) IsSummon(text string) bool {
	t := strings.ToLower(strings.TrimSpace(text))
	if t == "" {
		return false
	}
	return (st.Handle != "" && strings.Contains(t, st.Handle)) ||
		strings.Contains(t, "@supervisor") || strings.HasPrefix(t, "supervisor:")
}

// Summons are unread human messages that summon the supervisor.
func (st Settings) Summons(d *jsonx.Object) []channel.Message {
	var out []channel.Message
	for _, m := range channel.Unread(d) {
		if m.String("author") == "human" && st.IsSummon(m.String("text")) {
			out = append(out, m)
		}
	}
	return out
}

// Answerable are the open questions the supervisor may answer now: the coder
// is awaiting_user, no unread human message (unless summoned), and the grace
// window has passed (skipped when summoned).
func (st Settings) Answerable(d *jsonx.Object) []*jsonx.Object {
	if d.String("status") != "awaiting_user" {
		return nil
	}
	summoned := len(st.Summons(d)) > 0
	if !summoned && channel.HasUnreadHuman(d) {
		return nil
	}
	grace := st.Grace
	if summoned {
		grace = 0
	}
	var out []*jsonx.Object
	for _, q := range questions.Normalize(get(d, "questions_for_user")) {
		if get(q, "answered_by") != nil {
			continue
		}
		at, err := time.Parse(time.RFC3339, q.String("asked_at"))
		if err != nil {
			continue
		}
		if channel.Now().Sub(at) >= grace {
			out = append(out, q)
		}
	}
	return out
}

// Result is the outcome of a supervisor write.
type Result struct {
	OK        bool
	Reason    string
	MessageID string
}

// Answer records the supervisor's answer on the question and as an unread
// author=supervisor message the coder consumes like a human reply.
func (st Settings) Answer(s channel.Store, qid, text string) Result {
	text = strings.TrimSpace(text)
	if text == "" {
		return Result{Reason: "empty answer text"}
	}
	r := Result{Reason: "channel write failed"}
	stop := fmt.Errorf("stop")
	err := s.Mutate(func(d *jsonx.Object) error {
		if channel.HasUnreadHuman(d) && len(st.Summons(d)) == 0 {
			r = Result{Reason: "an unread human message is open; supervisor stands down"}
			return stop
		}
		qs := questions.Normalize(get(d, "questions_for_user"))
		t := now()
		matched := false
		for _, q := range qs {
			if questions.Cast(get(q, "id")) != qid {
				continue
			}
			if by := get(q, "answered_by"); by != nil {
				r = Result{Reason: fmt.Sprintf("question %s already answered by %s", qid, by)}
				return stop
			}
			q.Set("answered_by", "supervisor").Set("answer", text).Set("answered_at", t)
			matched = true
		}
		if !matched {
			r = Result{Reason: "no open question with id " + qid}
			return stop
		}
		d.Set("questions_for_user", toAny(qs))
		id := "sup-" + sha(qid + t + text)[:10]
		appendMessage(d, id, "[supervisor answer to Q"+qid+"] "+text, t)
		r = Result{OK: true, Reason: "answered", MessageID: id}
		return nil
	})
	if err != nil && err != stop {
		return Result{Reason: "channel write failed"}
	}
	return r
}

// Remind queues a throttled "[supervisor reminder]" for the coder; never two
// unread at once, never while the human is talking.
func (st Settings) Remind(s channel.Store, text string, force bool) Result {
	text = strings.TrimSpace(text)
	if text == "" {
		return Result{Reason: "empty reminder text"}
	}
	r := Result{Reason: "channel write failed"}
	stop := fmt.Errorf("stop")
	err := s.Mutate(func(d *jsonx.Object) error {
		if channel.HasUnreadHuman(d) {
			r = Result{Reason: "an unread human message is open; supervisor stands down"}
			return stop
		}
		if last := lastStamp(d, "supervisor", "last_reminder_at"); !force && !last.IsZero() {
			if since := channel.Now().Sub(last); since < st.RemindEvery {
				wait := int64(st.RemindEvery/time.Second) - int64(since/time.Second)
				r = Result{Reason: fmt.Sprintf("throttled: %ds until next reminder", wait)}
				return stop
			}
		}
		msgs := channel.NormalizeMessages(get(d, "user_communications"))
		if n := len(msgs); n > 0 {
			lastMsg := msgs[n-1]
			if !lastMsg.Bool("read") && lastMsg.String("author") == "supervisor" && strings.HasPrefix(lastMsg.String("text"), "[supervisor reminder]") {
				r = Result{Reason: "a supervisor reminder is already unread"}
				return stop
			}
		}
		t := now()
		id := "sup-rem-" + sha(text + t)[:8]
		appendMessage(d, id, "[supervisor reminder] "+text, t)
		agent(d, "supervisor").Set("last_seen", t).Set("last_reminder_at", t)
		r = Result{OK: true, Reason: "reminder sent", MessageID: id}
		return nil
	})
	if err != nil && err != stop {
		return Result{Reason: "channel write failed"}
	}
	return r
}

func appendMessage(d *jsonx.Object, id, text, at string) {
	msgs := channel.NormalizeMessages(get(d, "user_communications"))
	msgs = append(msgs, jsonx.NewObject().
		Set("id", id).Set("text", text).Set("received_at", at).Set("read", false).Set("author", "supervisor"))
	if len(msgs) > channel.MaxMessages {
		msgs = msgs[len(msgs)-channel.MaxMessages:]
	}
	out := make([]any, len(msgs))
	for i, m := range msgs {
		out[i] = m
	}
	d.Set("user_communications", out)
}

// lastStamp parses agents.<role>.<key>; zero when missing or invalid.
func lastStamp(d *jsonx.Object, role, key string) time.Time {
	agents := d.Object("agents")
	if agents == nil {
		return time.Time{}
	}
	a := agents.Object(role)
	if a == nil {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, a.String(key))
	if err != nil {
		return time.Time{}
	}
	return t
}

// ReportTask is the task a progress report is about.
type ReportTask struct {
	ID, Description, Status string
	StartedAt               any // string or nil
}

// ReportDue returns the task to report on when the coder is working and the
// report cadence has passed, else nil.
func (st Settings) ReportDue(d *jsonx.Object) *ReportTask {
	status := d.String("status")
	active := tasks.Active(tasks.Normalize(get(d, "tasks")))
	if active == nil && status != "working" {
		return nil
	}
	if last := lastStamp(d, "supervisor", "last_report_at"); !last.IsZero() && channel.Now().Sub(last) < st.ReportEvery {
		return nil
	}
	if active != nil {
		return taskOf(active)
	}
	if status == "" {
		status = "working"
	}
	return &ReportTask{Description: "(no active task - coder working)", Status: status}
}

func taskOf(t *jsonx.Object) *ReportTask {
	return &ReportTask{ID: t.String("id"), Description: t.String("description"), Status: t.String("status"), StartedAt: get(t, "started_at")}
}

// ForcedReportTask is the task for an on-demand report.
func ForcedReportTask(d *jsonx.Object) *ReportTask {
	if active := tasks.Active(tasks.Normalize(get(d, "tasks"))); active != nil {
		return taskOf(active)
	}
	status := "working"
	if s, ok := get(d, "status").(string); ok {
		status = s
	}
	return &ReportTask{Description: "(no active task - forced report)", Status: status}
}

// MarkReported stamps the report time and fingerprint.
func MarkReported(s channel.Store, fingerprint string) {
	s.Mutate(func(d *jsonx.Object) error {
		t := now()
		a := agent(d, "supervisor").Set("last_seen", t).Set("last_report_at", t)
		if fingerprint != "" {
			a.Set("last_report_fingerprint", fingerprint)
		}
		return nil
	})
}

// SelfRemindDue: the supervisor has not re-anchored within the remind window.
func (st Settings) SelfRemindDue(d *jsonx.Object) bool {
	last := lastStamp(d, "supervisor", "last_self_reminder_at")
	return last.IsZero() || channel.Now().Sub(last) >= st.RemindEvery
}

// MarkSelfReminded stamps the supervisor's self-anchor.
func MarkSelfReminded(s channel.Store) {
	s.Mutate(func(d *jsonx.Object) error {
		t := now()
		agent(d, "supervisor").Set("last_seen", t).Set("last_self_reminder_at", t)
		return nil
	})
}

// RulesChange is what changed in the watched rule files.
type RulesChange struct {
	FirstRun                bool
	Changed, Added, Removed []string
}

// RuleFile is one watched rule file.
type RuleFile struct{ Label, Path string }

// RulesChanges compares the rule files' hashes to the stored baseline and,
// unless peek, saves the current hashes as the new baseline.
func RulesChanges(files []RuleFile, baselinePath string, peek bool) RulesChange {
	current := map[string]string{}
	var labels []string
	for _, f := range files {
		if raw, err := os.ReadFile(f.Path); err == nil {
			if _, seen := current[f.Label]; !seen {
				labels = append(labels, f.Label)
			}
			current[f.Label] = sha(string(raw))
		}
	}

	stored := map[string]string{}
	var storedOrder []string
	firstRun := true
	if raw, err := os.ReadFile(baselinePath); err == nil {
		if v, err := jsonx.Decode(raw); err == nil {
			switch x := v.(type) {
			case *jsonx.Object:
				firstRun = false
				for _, k := range x.Keys() {
					stored[k] = questions.Cast(get(x, k))
					storedOrder = append(storedOrder, k)
				}
			case []any:
				firstRun = false
			}
		}
	}

	var ch RulesChange
	ch.FirstRun = firstRun
	for _, l := range labels {
		if old, ok := stored[l]; !ok {
			ch.Added = append(ch.Added, l)
		} else if old != current[l] {
			ch.Changed = append(ch.Changed, l)
		}
	}
	for _, l := range storedOrder {
		if _, ok := current[l]; !ok {
			ch.Removed = append(ch.Removed, l)
		}
	}
	if firstRun {
		ch.Added = nil
	}
	if !peek {
		out := jsonx.NewObject()
		for _, l := range labels {
			out.Set(l, current[l])
		}
		if b, err := jsonx.Pretty(out); err == nil {
			os.MkdirAll(filepath.Dir(baselinePath), 0o775)
			os.WriteFile(baselinePath, append(b, '\n'), 0o644)
		}
	}
	return ch
}

func sha(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func toAny(qs []*jsonx.Object) []any {
	out := make([]any, len(qs))
	for i, q := range qs {
		out[i] = q
	}
	return out
}

// Fingerprint hashes the report's meaningful state (not the elapsed time).
func Fingerprint(parts ...string) string { return sha(strings.Join(parts, "|")) }

// AutoAnswerText is the stand-in supervisor's answer: the question restated,
// its options, the best option (the coder's recommendation when given), and
// an instruction to research and decide.
func AutoAnswerText(q *jsonx.Object) string {
	lines := []string{"Question: " + strings.TrimSpace(questions.Cast(get(q, "question")))}
	if opts := q.Array("options"); len(opts) > 0 {
		lines = append(lines, "", "Options:")
		for _, o := range opts {
			lines = append(lines, "  "+strings.TrimSpace(questions.Cast(o)))
		}
	} else if obj := q.Object("options"); obj != nil && obj.Len() > 0 {
		lines = append(lines, "", "Options:")
		for _, k := range obj.Keys() {
			lines = append(lines, "  "+strings.TrimSpace(questions.Cast(get(obj, k))))
		}
	}
	rec := strings.TrimSpace(questions.Cast(get(q, "recommendation")))
	if rec != "" {
		lines = append(lines, "", "Best option: "+rec)
	} else {
		lines = append(lines, "", "Best option: use your own recommendation/judgement.")
	}
	return strings.Join(lines, "\n") + "\n\n" +
		"Please research the project, look for patterns, and read CODING_RULES.md to find the solution and apply that solution."
}

// AutoAnswerAndRemove answers one question and drops it in a single locked
// write; "" when it is gone or a human message is unread.
func AutoAnswerAndRemove(s channel.Store, qid string) string {
	id := ""
	s.Mutate(func(d *jsonx.Object) error {
		if channel.HasUnreadHuman(d) {
			return nil
		}
		var target *jsonx.Object
		var remaining []any
		for _, q := range questions.Normalize(get(d, "questions_for_user")) {
			if target == nil && questions.Cast(get(q, "id")) == qid {
				target = q
				continue
			}
			remaining = append(remaining, q)
		}
		if target == nil {
			return nil
		}
		t := now()
		id = "sup-" + sha(qid + t)[:10]
		appendMessage(d, id, "[supervisor answer to Q"+qid+"] "+AutoAnswerText(target), t)
		if remaining == nil {
			remaining = []any{}
		}
		d.Set("questions_for_user", remaining)
		return nil
	})
	return id
}
